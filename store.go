package main

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Node flags.
const (
	fDir       uint8 = 1 << iota
	fCloud           // online-only placeholder (OneDrive and friends); takes no space here
	fDenied          // folder we could not read
	fNoAnalyze       // skip for duplicate and blur checks
	fGone            // moved to the Recycle Bin during this session
	fHoldsLock       // folder with something locked somewhere inside
)

// Why something cannot be deleted from the app.
const (
	lockNone    uint8 = iota
	lockSystem        // Windows itself
	lockApps          // installed programs
	lockAppData       // settings and caches owned by apps
	lockLibrary       // game folders managed by a launcher
	lockUserDir       // Documents, Desktop, ... the folder itself, not its contents
	lockCloud         // online only
	lockDenied        // unreadable, so its contents are unknown
	lockRoot          // a drive or the folder being scanned
	lockHolds         // contains something locked
)

var lockNames = [...]string{"", "system", "apps", "appdata", "library", "userdir", "cloud", "denied", "root", "holds"}

type node struct {
	name   string
	size   int64
	mod    int64 // unix nanoseconds
	parent int32
	aux    int32 // index into store.dirs for folders
	kind   uint8
	flags  uint8
	lock   uint8
}

type dirInfo struct {
	first, count int32 // children are contiguous in store.nodes
	files        int32 // files below this folder
	kinds        [numKinds]int64
}

// store holds the scanned tree. Children of a folder are contiguous and every
// child has a higher index than its parent, so totals can be rolled up with one
// reverse pass.
type store struct {
	mu    sync.RWMutex
	nodes []node
	dirs  []dirInfo
}

func (s *store) isDir(id int32) bool { return s.nodes[id].flags&fDir != 0 }

func (s *store) addDir(n node) int32 {
	n.flags |= fDir
	n.aux = int32(len(s.dirs))
	s.dirs = append(s.dirs, dirInfo{})
	s.nodes = append(s.nodes, n)
	return int32(len(s.nodes) - 1)
}

func (s *store) dir(id int32) *dirInfo { return &s.dirs[s.nodes[id].aux] }

// path rebuilds the full path. Node 0 is a virtual parent of all scan roots, and
// scan roots carry their full path as their name.
func (s *store) path(id int32) string {
	var parts []string
	for id > 0 {
		parts = append(parts, s.nodes[id].name)
		id = s.nodes[id].parent
	}
	if len(parts) == 0 {
		return ""
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	root := strings.TrimRight(parts[0], `\/`)
	if len(parts) == 1 {
		return parts[0]
	}
	sep := string(filepath.Separator)
	return root + sep + strings.Join(parts[1:], sep)
}

// rollUp computes folder totals after the walk.
func (s *store) rollUp() {
	for i := len(s.nodes) - 1; i > 0; i-- {
		n := &s.nodes[i]
		p := &s.nodes[n.parent]
		pd := &s.dirs[p.aux]
		p.size += n.size
		if n.flags&fDir != 0 {
			d := &s.dirs[n.aux]
			pd.files += d.files
			for k := range d.kinds {
				pd.kinds[k] += d.kinds[k]
			}
		} else {
			pd.files++
			pd.kinds[n.kind] += n.size
		}
		if n.lock != lockNone || n.flags&fHoldsLock != 0 {
			p.flags |= fHoldsLock
		}
	}
}

// remove marks a node (and everything below it) as gone and takes its size off
// every folder above it.
func (s *store) remove(id int32) {
	n := &s.nodes[id]
	if n.flags&fGone != 0 {
		return
	}
	size := n.size
	files := int32(1)
	var kinds [numKinds]int64
	if n.flags&fDir != 0 {
		d := s.dir(id)
		files, kinds = d.files, d.kinds
		s.markGoneBelow(id)
	} else {
		kinds[n.kind] = size
	}
	n.flags |= fGone
	for p := n.parent; ; p = s.nodes[p].parent {
		s.nodes[p].size -= size
		d := s.dir(p)
		d.files -= files
		for k := range kinds {
			d.kinds[k] -= kinds[k]
		}
		if p == 0 {
			return
		}
	}
}

func (s *store) markGoneBelow(id int32) {
	d := s.dir(id)
	for c := d.first; c < d.first+d.count; c++ {
		if s.isDir(c) {
			s.markGoneBelow(c)
		}
		s.nodes[c].flags |= fGone
	}
}

// children returns the live children, biggest first.
func (s *store) children(id int32) []int32 {
	d := s.dir(id)
	out := make([]int32, 0, d.count)
	for c := d.first; c < d.first+d.count; c++ {
		if s.nodes[c].flags&fGone == 0 {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := &s.nodes[out[i]], &s.nodes[out[j]]
		if a.size != b.size {
			return a.size > b.size
		}
		return a.name < b.name
	})
	return out
}

// lockOf says why an item may not be deleted, or lockNone.
func (s *store) lockOf(id int32) uint8 {
	if id <= 0 {
		return lockRoot
	}
	n := &s.nodes[id]
	if n.lock != lockNone {
		return n.lock
	}
	if n.parent == 0 {
		return lockRoot
	}
	if n.flags&fHoldsLock != 0 {
		return lockHolds
	}
	return lockNone
}

func (s *store) isBelow(id, ancestor int32) bool {
	for id > ancestor {
		id = s.nodes[id].parent
	}
	return id == ancestor
}
