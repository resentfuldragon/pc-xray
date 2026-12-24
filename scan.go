package main

import (
	"container/heap"
	"container/list"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Where an item in the review list was picked.
const (
	fromSpace = "space"
	fromDups  = "dups"
	fromBlur  = "blur"
)

type scan struct {
	id      int64
	roots   []string
	g       *guard
	started time.Time
	ctx     context.Context
	cancel  context.CancelFunc

	walk   walkStats
	ready  atomic.Bool // the tree is complete
	wdone  atomic.Int64
	dupPr  progress
	blurPr progress
	trash  trashState

	// Everything below is guarded by s.mu once ready is set.
	s       *store
	groups  []dupGroup
	groupOf map[int32]int32
	hits    []blurHit
	marks   map[int32]string
	thumbs  *thumbCache
}

type trashState struct {
	mu          sync.Mutex
	Running     bool        `json:"running"`
	Run         int         `json:"run"` // counts finished runs
	Done        int         `json:"done"`
	Total       int         `json:"total"`
	Moved       int         `json:"moved"`
	MovedSize   int64       `json:"movedSize"`
	Failed      []trashFail `json:"failed"`
	FailedCount int         `json:"failedCount"`
}

type trashFail struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

var scanIDs atomic.Int64

func startScan(g *guard, roots []string, minDup int64) *scan {
	ctx, cancel := context.WithCancel(context.Background())
	sc := &scan{id: scanIDs.Add(1), roots: roots, g: g, started: time.Now(), ctx: ctx, cancel: cancel,
		marks: map[int32]string{}, groupOf: map[int32]int32{}, thumbs: newThumbCache()}
	sc.walk.current.Store("")
	go func() {
		s := walk(ctx, g, roots, min(16, runtime.NumCPU()*2), &sc.walk)
		sc.wdone.Store(time.Since(sc.started).Milliseconds())
		if ctx.Err() != nil {
			return
		}
		sc.s = s
		sc.ready.Store(true)
		go func() {
			groups := findDuplicates(ctx, s, minDup, min(3, runtime.NumCPU()), &sc.dupPr)
			s.mu.Lock()
			sc.groups = groups
			for i, gr := range groups {
				for _, id := range gr.ids {
					sc.groupOf[id] = int32(i)
				}
			}
			s.mu.Unlock()
			sc.dupPr.finish(ctx)
		}()
		go func() {
			hits := findBlurry(ctx, s, max(1, min(6, runtime.NumCPU()-1)), &sc.blurPr, func(id int32, thumb func() []byte) {
				if sc.thumbs.room() {
					sc.thumbs.put(thumbKey{id, thumbSmall}, thumb(), true)
				}
			})
			s.mu.Lock()
			sc.hits = hits
			s.mu.Unlock()
			sc.blurPr.finish(ctx)
		}()
	}()
	return sc
}

// ---- marks ----

// covered reports whether an item or a folder above it is in the review list.
func (sc *scan) covered(id int32) bool {
	for ; id > 0; id = sc.s.nodes[id].parent {
		if _, ok := sc.marks[id]; ok {
			return true
		}
	}
	return false
}

// picked returns the marked items without those already inside a marked folder.
func (sc *scan) picked() []int32 {
	out := make([]int32, 0, len(sc.marks))
	for id := range sc.marks {
		if sc.s.nodes[id].flags&fGone == 0 && !sc.covered(sc.s.nodes[id].parent) {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := sc.s.nodes[out[i]].size, sc.s.nodes[out[j]].size
		if a != b {
			return a > b
		}
		return out[i] < out[j]
	})
	return out
}

func (sc *scan) live(gr *dupGroup) []int32 {
	out := make([]int32, 0, len(gr.ids))
	for _, id := range gr.ids {
		if sc.s.nodes[id].flags&fGone == 0 {
			out = append(out, id)
		}
	}
	return out
}

// unmarkedCopies lists the copies of a duplicate that would survive.
func (sc *scan) unmarkedCopies(gi int32) []int32 {
	var out []int32
	for _, id := range sc.live(&sc.groups[gi]) {
		if !sc.covered(id) {
			out = append(out, id)
		}
	}
	return out
}

// allMarked counts the duplicates that would lose every copy.
func (sc *scan) allMarked() int {
	n := 0
	for gi := range sc.groups {
		if len(sc.unmarkedCopies(int32(gi))) == 0 && len(sc.live(&sc.groups[gi])) > 0 {
			n++
		}
	}
	return n
}

// mark adds or removes one item. The returned word says why it was refused.
func (sc *scan) mark(id int32, on bool, src string) string {
	if id <= 0 || int(id) >= len(sc.s.nodes) || sc.s.nodes[id].flags&fGone != 0 {
		return "gone"
	}
	if !on {
		delete(sc.marks, id)
		return ""
	}
	if _, ok := sc.marks[id]; ok {
		return ""
	}
	if l := sc.s.lockOf(id); l != lockNone {
		return lockNames[l]
	}
	if src == fromDups {
		if gi, ok := sc.groupOf[id]; ok && !sc.covered(id) && len(sc.unmarkedCopies(gi)) <= 1 {
			return "last"
		}
	}
	sc.marks[id] = src
	return ""
}

var copyName = regexp.MustCompile(`(?i)( - copy|\bcopy( of)?\b| \(\d+\)|[ _-]\d$|\bkopie\b|\bcopie\b)`)

// keeper picks which copy to keep under a rule.
func (sc *scan) keeper(ids []int32, rule string) int32 {
	score := func(id int32) int {
		p := sc.s.path(id)
		base := filepath.Base(p)
		n := 0
		if copyName.MatchString(strings.TrimSuffix(base, filepath.Ext(base))) {
			n += 4
		}
		low := strings.ToLower(filepath.ToSlash(filepath.Dir(p))) + "/"
		for _, w := range []string{"/downloads/", "/temp/", "/tmp/", "/desktop/"} {
			if strings.Contains(low, w) {
				n += 2
			}
		}
		if strings.Contains(low, "backup") || strings.Contains(low, " - copy") {
			n++
		}
		return n
	}
	best := ids[0]
	for _, id := range ids[1:] {
		a, b := &sc.s.nodes[id], &sc.s.nodes[best]
		better := false
		switch rule {
		case "newest":
			better = a.mod > b.mod
		case "oldest":
			better = a.mod < b.mod
		default:
			if x, y := score(id), score(best); x != y {
				better = x < y
			} else if a.mod != b.mod {
				better = a.mod < b.mod
			} else {
				better = len(sc.s.path(id)) < len(sc.s.path(best))
			}
		}
		if better {
			best = id
		}
	}
	return best
}

// pickDuplicates marks all but one copy in every group, or in the groups of one
// kind of file (-1 for all).
func (sc *scan) pickDuplicates(rule string, kind int) {
	do := func(gi int32) {
		ids := sc.live(&sc.groups[gi])
		if len(ids) == 0 || (kind >= 0 && int(sc.s.nodes[ids[0]].kind) != kind) {
			return
		}
		for _, id := range ids {
			if sc.marks[id] == fromDups {
				delete(sc.marks, id)
			}
		}
		if rule == "none" || len(ids) < 2 {
			return
		}
		var free []int32 // never keep a copy that is going away with its folder
		for _, id := range ids {
			if !sc.covered(id) {
				free = append(free, id)
			}
		}
		if len(free) < 2 {
			return
		}
		keep := sc.keeper(free, rule)
		for _, id := range free {
			if id != keep {
				sc.mark(id, true, fromDups)
			}
		}
	}
	for gi := range sc.groups {
		do(int32(gi))
	}
}

// ---- moving to the Recycle Bin / Trash ----

type trashItem struct {
	id   int32
	path string
	size int64
	dir  bool
}

// verify checks an item against the disk right before it is moved. Anything that
// is not exactly what was reviewed is left alone.
func (sc *scan) verify(id int32) (trashItem, string) {
	s := sc.s
	s.mu.RLock()
	n := s.nodes[id]
	it := trashItem{id: id, path: s.path(id), size: n.size, dir: n.flags&fDir != 0}
	lock := s.lockOf(id)
	files := int32(0)
	if it.dir {
		files = s.dir(id).files
	}
	var keep []int32
	var keepPaths []string
	needKeep := false
	if gi, ok := sc.groupOf[id]; ok && !it.dir {
		keep = sc.unmarkedCopies(gi)
		needKeep = len(keep) > 0
		for _, k := range keep {
			keepPaths = append(keepPaths, s.path(k))
		}
	}
	s.mu.RUnlock()
	if n.flags&fGone != 0 {
		return it, "Already gone"
	}
	if lock != lockNone {
		return it, "Protected"
	}
	e, err := lookup(it.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return it, "Not there any more"
	case err != nil:
		return it, "Could not be read"
	case e.link || e.dir != it.dir || e.cloud:
		return it, "Changed since the scan"
	}
	var tree *store
	if it.dir {
		// Read the folder again: nothing in it may be new, changed in size or protected.
		var st walkStats
		now := walk(context.Background(), sc.g, []string{it.path}, 4, &st)
		if now.nodes[1].flags&(fDenied|fHoldsLock) != 0 || now.nodes[1].lock != lockNone {
			return it, "Contains something protected"
		}
		if now.dirs[1].files != files || now.nodes[1].size != it.size {
			return it, "Contents changed since the scan"
		}
		tree = now
	} else if e.size != n.size || e.mod != n.mod {
		return it, "Changed since the scan"
	}
	if needKeep {
		safe := false
		for i, k := range keep {
			ke, err := lookup(keepPaths[i])
			if err == nil && !ke.dir && ke.size == s.nodes[k].size && ke.mod == s.nodes[k].mod {
				safe = true
				break
			}
		}
		if !safe {
			return it, "The copy you are keeping has changed or is missing"
		}
	}
	return it, trashCheck(it.path, it.size, tree)
}

func (sc *scan) runTrash() bool {
	t := &sc.trash
	t.mu.Lock()
	if t.Running {
		t.mu.Unlock()
		return false
	}
	sc.s.mu.RLock()
	ids := sc.picked()
	sc.s.mu.RUnlock()
	t.Running, t.Done, t.Total, t.Moved, t.MovedSize, t.Failed, t.FailedCount = true, 0, len(ids), 0, 0, nil, 0
	t.mu.Unlock()

	go func() {
		fail := func(p, why string) {
			t.mu.Lock()
			t.Done++
			t.FailedCount++
			if len(t.Failed) < 200 {
				t.Failed = append(t.Failed, trashFail{p, why})
			}
			t.mu.Unlock()
		}
		const batch = 40
		for len(ids) > 0 {
			n := min(batch, len(ids))
			var items []trashItem
			for _, id := range ids[:n] {
				it, why := sc.verify(id)
				if why != "" {
					fail(it.path, why)
					if why == "Not there any more" {
						sc.s.mu.Lock()
						sc.s.remove(id)
						delete(sc.marks, id)
						sc.s.mu.Unlock()
					}
					continue
				}
				items = append(items, it)
			}
			ids = ids[n:]
			if len(items) == 0 {
				continue
			}
			errs := trashPaths(items)
			for i, it := range items {
				if errs[i] != "" {
					fail(it.path, errs[i])
					continue
				}
				sc.s.mu.Lock()
				sc.s.remove(it.id)
				for m := range sc.marks {
					if sc.s.nodes[m].flags&fGone != 0 {
						delete(sc.marks, m)
					}
				}
				sc.s.mu.Unlock()
				t.mu.Lock()
				t.Done++
				t.Moved++
				t.MovedSize += it.size
				t.mu.Unlock()
			}
		}
		t.mu.Lock()
		t.Running = false
		t.Run++
		t.mu.Unlock()
	}()
	return true
}

// ---- biggest files ----

type sizeHeap struct {
	s   *store
	ids []int32
}

func (h sizeHeap) Len() int           { return len(h.ids) }
func (h sizeHeap) Less(i, j int) bool { return h.s.nodes[h.ids[i]].size < h.s.nodes[h.ids[j]].size }
func (h sizeHeap) Swap(i, j int)      { h.ids[i], h.ids[j] = h.ids[j], h.ids[i] }
func (h *sizeHeap) Push(x any)        { h.ids = append(h.ids, x.(int32)) }
func (h *sizeHeap) Pop() any {
	x := h.ids[len(h.ids)-1]
	h.ids = h.ids[:len(h.ids)-1]
	return x
}

func biggest(s *store, under int32, kind int, limit int) []int32 {
	h := &sizeHeap{s: s}
	for i := under + 1; i < int32(len(s.nodes)); i++ {
		n := &s.nodes[i]
		if n.flags&(fDir|fGone) != 0 || (kind >= 0 && int(n.kind) != kind) || n.size == 0 {
			continue
		}
		if len(h.ids) >= limit && n.size <= s.nodes[h.ids[0]].size {
			continue
		}
		if under > 0 && !s.isBelow(i, under) {
			continue
		}
		heap.Push(h, i)
		if len(h.ids) > limit {
			heap.Pop(h)
		}
	}
	sort.Slice(h.ids, func(a, b int) bool { return s.nodes[h.ids[a]].size > s.nodes[h.ids[b]].size })
	return h.ids
}

// ---- thumbnails ----

const (
	thumbSmall = 420
	thumbLarge = 1800
)

type thumbKey struct {
	id   int32
	long int
}

type thumbCache struct {
	mu     sync.Mutex
	m      map[thumbKey]*list.Element
	lru    *list.List
	pinned map[thumbKey][]byte
	bytes  int
	slots  chan struct{}
}

type thumbVal struct {
	k thumbKey
	b []byte
}

func newThumbCache() *thumbCache {
	return &thumbCache{m: map[thumbKey]*list.Element{}, lru: list.New(), pinned: map[thumbKey][]byte{}, slots: make(chan struct{}, 4)}
}

func (c *thumbCache) room() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bytes < 80<<20
}

func (c *thumbCache) put(k thumbKey, b []byte, pin bool) {
	if b == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if pin {
		c.pinned[k] = b
		c.bytes += len(b)
		return
	}
	c.m[k] = c.lru.PushFront(thumbVal{k, b})
	for c.lru.Len() > 300 {
		e := c.lru.Back()
		delete(c.m, e.Value.(thumbVal).k)
		c.lru.Remove(e)
	}
}

func (c *thumbCache) get(k thumbKey) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if b, ok := c.pinned[k]; ok {
		return b
	}
	if e, ok := c.m[k]; ok {
		c.lru.MoveToFront(e)
		return e.Value.(thumbVal).b
	}
	return nil
}

func (sc *scan) thumb(ctx context.Context, id int32, long int) ([]byte, error) {
	k := thumbKey{id, long}
	if b := sc.thumbs.get(k); b != nil {
		return b, nil
	}
	sc.s.mu.RLock()
	n := sc.s.nodes[id]
	p := sc.s.path(id)
	sc.s.mu.RUnlock()
	if n.flags&(fDir|fCloud|fGone) != 0 || !canView(n.name) {
		return nil, errors.New("no preview")
	}
	select {
	case sc.thumbs.slots <- struct{}{}:
		defer func() { <-sc.thumbs.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if b := sc.thumbs.get(k); b != nil {
		return b, nil
	}
	img, orient, err := loadImage(p, 0)
	if err != nil {
		return nil, err
	}
	b, err := renderJPEG(img, orient, long, 84)
	if err == nil {
		sc.thumbs.put(k, b, false)
	}
	return b, err
}
