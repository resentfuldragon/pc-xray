package main

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"sort"
	"sync"
	"sync/atomic"
)

type dupGroup struct {
	size int64
	ids  []int32 // oldest first
}

type progress struct {
	state       atomic.Int32 // 0 waiting, 1 running, 2 done, 3 stopped
	done, total atomic.Int64
}

const (
	stWaiting int32 = iota
	stRunning
	stDone
	stStopped
)

// finish is called once the results are in place, so "done" is never seen early.
func (p *progress) finish(ctx context.Context) {
	if ctx.Err() != nil {
		p.state.Store(stStopped)
	} else {
		p.state.Store(stDone)
	}
}

const sampleSize = 16 << 10

type digest [sha256.Size]byte

// findDuplicates groups files with identical contents. It narrows down by size,
// then by three small samples, and only then reads whole files, so a group is
// always backed by a full SHA-256 match.
func findDuplicates(ctx context.Context, s *store, minSize int64, workers int, pr *progress) []dupGroup {
	pr.state.Store(stRunning)
	var cand []int32
	s.mu.RLock()
	for i := int32(1); i < int32(len(s.nodes)); i++ {
		n := &s.nodes[i]
		if n.flags&(fDir|fCloud|fNoAnalyze|fGone) != 0 || n.lock != lockNone || n.size < minSize || n.size == 0 {
			continue
		}
		if programParts[extOf(n.name)] {
			continue
		}
		cand = append(cand, i)
	}
	sort.Slice(cand, func(a, b int) bool { return s.nodes[cand[a]].size > s.nodes[cand[b]].size })
	var same []int32
	for i := 0; i < len(cand); {
		j := i + 1
		for j < len(cand) && s.nodes[cand[j]].size == s.nodes[cand[i]].size {
			j++
		}
		if j-i > 1 {
			same = append(same, cand[i:j]...)
		}
		i = j
	}
	s.mu.RUnlock()

	type key struct {
		size int64
		sum  digest
	}
	// hashAll hashes the given files in parallel and returns the groups of two or more.
	hashAll := func(ids []int32, full bool) map[key][]int32 {
		sums := make([]digest, len(ids))
		ok := make([]bool, len(ids))
		var next atomic.Int64
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, 1<<20)
				for ctx.Err() == nil {
					i := int(next.Add(1) - 1)
					if i >= len(ids) {
						return
					}
					n := &s.nodes[ids[i]]
					p := s.path(ids[i])
					if full {
						sums[i], ok[i] = hashFull(ctx, p, n.size, buf, &pr.done)
					} else {
						sums[i], ok[i] = hashSample(p, n.size, buf)
					}
				}
			}()
		}
		wg.Wait()
		m := map[key][]int32{}
		for i, id := range ids {
			if ok[i] {
				k := key{s.nodes[id].size, sums[i]}
				m[k] = append(m[k], id)
			}
		}
		for k, v := range m {
			if len(v) < 2 {
				delete(m, k)
			}
		}
		return m
	}

	sampled := hashAll(same, false)
	var groups []dupGroup
	var fullIDs []int32
	var total int64
	for k, ids := range sampled {
		if k.size <= 3*sampleSize { // the samples already covered every byte
			groups = append(groups, dupGroup{k.size, ids})
			continue
		}
		fullIDs = append(fullIDs, ids...)
		total += k.size * int64(len(ids))
	}
	pr.total.Store(total)
	sort.Slice(fullIDs, func(a, b int) bool { return s.nodes[fullIDs[a]].size > s.nodes[fullIDs[b]].size })
	if ctx.Err() == nil {
		for k, ids := range hashAll(fullIDs, true) {
			groups = append(groups, dupGroup{k.size, ids})
		}
	}

	out := groups[:0]
	for _, g := range groups {
		g.ids = dropHardLinks(s, g.ids)
		if len(g.ids) < 2 {
			continue
		}
		sort.Slice(g.ids, func(a, b int) bool {
			x, y := &s.nodes[g.ids[a]], &s.nodes[g.ids[b]]
			if x.mod != y.mod {
				return x.mod < y.mod
			}
			return g.ids[a] < g.ids[b]
		})
		out = append(out, g)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a].size*int64(len(out[a].ids)-1), out[b].size*int64(len(out[b].ids)-1)
		if x != y {
			return x > y
		}
		return out[a].ids[0] < out[b].ids[0]
	})
	return out
}

func hashSample(path string, size int64, buf []byte) (d digest, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Size() != size {
		return
	}
	h := sha256.New()
	if size <= 3*sampleSize {
		if n, err := io.CopyBuffer(h, f, buf); err != nil || n != size {
			return
		}
	} else {
		for _, off := range [3]int64{0, size/2 - sampleSize/2, size - sampleSize} {
			if _, err := f.ReadAt(buf[:sampleSize], off); err != nil {
				return
			}
			h.Write(buf[:sampleSize])
		}
	}
	h.Sum(d[:0])
	return d, true
}

func hashFull(ctx context.Context, path string, size int64, buf []byte, done *atomic.Int64) (d digest, ok bool) {
	var read int64
	defer func() { done.Add(size - read) }() // keep the progress bar honest when a file is skipped
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	h := sha256.New()
	for ctx.Err() == nil {
		n, err := f.Read(buf)
		h.Write(buf[:n])
		read += int64(n)
		done.Add(int64(n))
		if err == io.EOF {
			break
		}
		if err != nil {
			return
		}
	}
	if ctx.Err() != nil || read != size {
		return
	}
	h.Sum(d[:0])
	return d, true
}

// dropHardLinks removes extra names for the same file on disk: deleting one of
// those frees nothing.
func dropHardLinks(s *store, ids []int32) []int32 {
	var out []int32
	var infos []os.FileInfo
next:
	for _, id := range ids {
		fi, err := os.Stat(s.path(id))
		if err != nil {
			continue
		}
		for _, o := range infos {
			if os.SameFile(o, fi) {
				continue next
			}
		}
		out = append(out, id)
		infos = append(infos, fi)
	}
	return out
}
