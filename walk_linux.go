//go:build linux

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func toEntry(fi fs.FileInfo) entry {
	m := fi.Mode()
	e := entry{name: fi.Name(), mod: fi.ModTime().UnixNano(), dir: m.IsDir()}
	switch {
	case m.IsRegular():
		e.size = fi.Size()
		// Virtual machine disks and the like claim far more than they use.
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && e.size > 1<<20 && st.Blocks*512 < e.size/10*9 {
			e.size, e.sparse = st.Blocks*512, true
		}
	case !m.IsDir():
		e.link = true
	}
	return e
}

func listDir(path string) ([]entry, error) {
	list, err := os.ReadDir(path)
	out := make([]entry, 0, len(list))
	for _, d := range list {
		if fi, e := d.Info(); e == nil {
			out = append(out, toEntry(fi))
		}
	}
	return out, err
}

func lookup(path string) (entry, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return entry{}, err
	}
	return toEntry(fi), nil
}

// realPath follows links, so a folder is judged by where it really is.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// foldPath makes two spellings of the same path equal.
func foldPath(p string) string { return p }
