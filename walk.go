package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// entry is one directory item as reported by the OS listing.
type entry struct {
	name   string
	size   int64
	mod    int64
	dir    bool
	link   bool // junction or symlink: shown as nothing, never followed
	cloud  bool // online-only placeholder
	system bool // hidden + system, e.g. pagefile.sys or desktop.ini
	odd    bool // a name Windows itself trips over
	sparse bool // takes less room than its length; size is what it really takes
}

type walkStats struct {
	files, folders, bytes, denied atomic.Int64
	current                       atomic.Value // string
}

type walkJob struct {
	id        int32
	path      string
	lock      uint8 // inherited
	noAnalyze bool
}

func walk(ctx context.Context, g *guard, roots []string, workers int, st *walkStats) *store {
	s := &store{}
	s.addDir(node{parent: 0})
	var (
		qmu     sync.Mutex
		cond    = sync.NewCond(&qmu)
		queue   []walkJob
		pending int
	)
	s.dirs[0].first = 1
	s.dirs[0].count = int32(len(roots))
	for _, r := range roots {
		lock, na := g.classifyRoot(r)
		id := s.addDir(node{name: r, parent: 0, lock: lock})
		if na {
			s.nodes[id].flags |= fNoAnalyze
		}
		queue = append(queue, walkJob{id, r, lock, na})
		pending++
	}

	visit := func(j walkJob) []walkJob {
		st.current.Store(j.path)
		list, err := listDir(j.path)
		if err != nil {
			st.denied.Add(1)
			s.mu.Lock()
			s.nodes[j.id].flags |= fDenied
			if s.nodes[j.id].lock == lockNone {
				s.nodes[j.id].lock = lockDenied
			}
			s.mu.Unlock()
			if len(list) == 0 {
				return nil
			}
		}
		// A folder with DLLs in it is a program someone unpacked or installed
		// outside Program Files. Its duplicates are there for a reason.
		if !j.noAnalyze && !g.self[norm(j.path)] {
			for _, e := range list {
				if !e.dir && len(e.name) > 4 && strings.EqualFold(e.name[len(e.name)-4:], ".dll") {
					j.noAnalyze = true
					break
				}
			}
		}
		var (
			next    []walkJob
			nodes   = make([]node, 0, len(list))
			bytes   int64
			files   int64
			skipped bool
		)
		for _, e := range list {
			if e.link {
				continue
			}
			n := node{name: e.name, mod: e.mod, parent: j.id, lock: j.lock}
			if j.noAnalyze {
				n.flags |= fNoAnalyze
			}
			full := filepath.Join(j.path, e.name)
			if e.dir {
				if g.skip[full] {
					skipped = true
					continue
				}
				l, inh, na := g.classify(full, e.name)
				na = na || j.noAnalyze
				down := j.lock
				if g.open[norm(full)] {
					down, na = lockNone, false
					n.lock = l
				}
				if n.lock == lockNone {
					n.lock = l
				}
				if down == lockNone && inh {
					down = l
				}
				n.flags |= fDir
				if na {
					n.flags |= fNoAnalyze
				}
				next = append(next, walkJob{int32(len(nodes)), full, down, na}) // id fixed up below
			} else {
				n.kind = kindOf(e.name)
				n.size = e.size
				if n.kind == kindVideo && e.size < 1<<20 && extOf(e.name) == "ts" {
					n.kind = kindDoc // TypeScript, not a TV recording
				}
				if e.cloud {
					n.size = 0
					n.flags |= fCloud
					if n.lock == lockNone {
						n.lock = lockCloud
					}
				}
				if n.lock == lockNone {
					n.lock = g.fileLock(j.path, e)
				}
				if e.sparse {
					n.flags |= fNoAnalyze
				}
				bytes += n.size
				files++
			}
			nodes = append(nodes, n)
		}
		s.mu.Lock()
		first := int32(len(s.nodes))
		for i := range nodes {
			if nodes[i].flags&fDir != 0 {
				nodes[i].aux = int32(len(s.dirs))
				s.dirs = append(s.dirs, dirInfo{})
			}
		}
		s.nodes = append(s.nodes, nodes...)
		if skipped { // another file system is attached in here, so the folder has to stay
			s.nodes[j.id].flags |= fHoldsLock
		}
		d := &s.dirs[s.nodes[j.id].aux]
		d.first, d.count = first, int32(len(nodes))
		s.mu.Unlock()
		for i := range next {
			next[i].id += first
		}
		st.files.Add(files)
		st.folders.Add(int64(len(next)))
		st.bytes.Add(bytes)
		return next
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				qmu.Lock()
				for len(queue) == 0 && pending > 0 {
					cond.Wait()
				}
				if pending == 0 {
					qmu.Unlock()
					return
				}
				j := queue[len(queue)-1]
				queue = queue[:len(queue)-1]
				qmu.Unlock()
				var next []walkJob
				if ctx.Err() == nil {
					next = visit(j)
				}
				qmu.Lock()
				queue = append(queue, next...)
				pending += len(next) - 1
				cond.Broadcast()
				qmu.Unlock()
			}
		}()
	}
	wg.Wait()
	s.rollUp()
	return s
}
