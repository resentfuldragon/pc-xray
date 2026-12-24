//go:build windows

package main

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	attrOffline       = 0x1000
	attrRecallOnOpen  = 0x40000
	attrRecallOnRead  = 0x400000
	tagNameSurrogate  = 0x20000000 // set on junctions and symlinks, not on OneDrive items
	findExInfoBasic   = 1
	findFirstExLarge  = 2
	findExSearchMatch = 0
)

var (
	modkernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procFindFirstFileExW = modkernel32.NewProc("FindFirstFileExW")
)

// longPath lets Windows calls reach paths over 260 characters.
func longPath(p string) string {
	if strings.HasPrefix(p, `\\?\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

func toEntry(fd *windows.Win32finddata) entry {
	a := fd.FileAttributes
	e := entry{
		name:   windows.UTF16ToString(fd.FileName[:]),
		size:   int64(fd.FileSizeHigh)<<32 | int64(fd.FileSizeLow),
		mod:    fd.LastWriteTime.Nanoseconds(),
		dir:    a&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		link:   a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && fd.Reserved0&tagNameSurrogate != 0,
		system: a&windows.FILE_ATTRIBUTE_SYSTEM != 0 && a&windows.FILE_ATTRIBUTE_HIDDEN != 0,
	}
	// Reading one of these would make Windows download it.
	e.cloud = !e.dir && a&(attrOffline|attrRecallOnOpen|attrRecallOnRead) != 0
	// Most programs, Go included, quietly drop these endings and would open a
	// different file.
	e.odd = strings.HasSuffix(e.name, ".") || strings.HasSuffix(e.name, " ")
	return e
}

func findFirst(pattern string, fd *windows.Win32finddata) (windows.Handle, error) {
	pat, err := windows.UTF16PtrFromString(pattern)
	if err != nil {
		return windows.InvalidHandle, err
	}
	r, _, e := procFindFirstFileExW.Call(uintptr(unsafe.Pointer(pat)), findExInfoBasic,
		uintptr(unsafe.Pointer(fd)), findExSearchMatch, 0, findFirstExLarge)
	if h := windows.Handle(r); h != windows.InvalidHandle {
		return h, nil
	}
	return windows.InvalidHandle, e
}

func listDir(path string) ([]entry, error) {
	var fd windows.Win32finddata
	h, err := findFirst(longPath(strings.TrimRight(path, `\`)+`\*`), &fd)
	if err == windows.ERROR_FILE_NOT_FOUND {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer windows.FindClose(h)
	var out []entry
	for {
		if e := toEntry(&fd); e.name != "." && e.name != ".." {
			out = append(out, e)
		}
		if err := windows.FindNextFile(h, &fd); err != nil {
			if err == windows.ERROR_NO_MORE_FILES {
				return out, nil
			}
			return out, err
		}
	}
}

func lookup(path string) (entry, error) {
	var fd windows.Win32finddata
	h, err := findFirst(longPath(strings.TrimRight(path, `\`)), &fd)
	if err != nil {
		return entry{}, err
	}
	windows.FindClose(h)
	return toEntry(&fd), nil
}

// realPath follows junctions and links, so a folder is judged by where it really is.
func realPath(p string) string {
	u, err := windows.UTF16PtrFromString(longPath(p))
	if err != nil {
		return p
	}
	h, err := windows.CreateFile(u, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return p
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return p
	}
	r := windows.UTF16ToString(buf[:n])
	if s, ok := strings.CutPrefix(r, `\\?\`); ok && len(s) >= 3 && s[1] == ':' {
		return s
	}
	return p // on a network share or a disk without a letter
}

// foldPath makes two spellings of the same path equal.
func foldPath(p string) string { return strings.ToLower(p) }
