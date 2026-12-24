//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modshell32           = windows.NewLazySystemDLL("shell32.dll")
	modole32             = windows.NewLazySystemDLL("ole32.dll")
	procSHFileOperationW = modshell32.NewProc("SHFileOperationW")
	procCoCreateInstance = modole32.NewProc("CoCreateInstance")
	mainWindow           atomic.Uintptr
)

type disk struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Usb   bool   `json:"usb"`
}

func listDisks() []disk {
	out := []disk{}
	mask, _ := windows.GetLogicalDrives()
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		t := windows.GetDriveType(p)
		if t != windows.DRIVE_FIXED && t != windows.DRIVE_REMOVABLE {
			continue
		}
		d := disk{Path: root, Usb: t == windows.DRIVE_REMOVABLE}
		if windows.GetDiskFreeSpaceEx(p, nil, &d.Total, &d.Free) != nil || d.Total == 0 {
			continue
		}
		var name [windows.MAX_PATH + 1]uint16
		if windows.GetVolumeInformation(p, &name[0], uint32(len(name)), nil, nil, nil, nil, 0) == nil {
			d.Label = windows.UTF16ToString(name[:])
		}
		out = append(out, d)
	}
	return out
}

var personal = []struct {
	name string
	id   *windows.KNOWNFOLDERID
}{
	{"Downloads", windows.FOLDERID_Downloads}, {"Pictures", windows.FOLDERID_Pictures},
	{"Videos", windows.FOLDERID_Videos}, {"Documents", windows.FOLDERID_Documents},
	{"Desktop", windows.FOLDERID_Desktop}, {"Music", windows.FOLDERID_Music},
}

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func listPlaces() []place {
	out := []place{}
	for _, f := range personal {
		if p, err := windows.KnownFolderPath(f.id, 0); err == nil {
			if _, err := os.Stat(p); err == nil {
				out = append(out, place{f.name, p})
			}
		}
	}
	return out
}

func newGuard() *guard {
	g := &guard{inherit: map[string]uint8{}, self: map[string]bool{}, skip: map[string]bool{}}
	known := func(id *windows.KNOWNFOLDERID, lock uint8) {
		if p, err := windows.KnownFolderPath(id, 0); err == nil && p != "" {
			g.inherit[norm(p)] = lock
			g.inherit[norm(realPath(p))] = lock
		}
	}
	known(windows.FOLDERID_Windows, lockSystem)
	known(windows.FOLDERID_ProgramFiles, lockApps)
	known(windows.FOLDERID_ProgramFilesX64, lockApps)
	known(windows.FOLDERID_ProgramFilesX86, lockApps)
	known(windows.FOLDERID_ProgramData, lockApps)
	known(windows.FOLDERID_LocalAppData, lockAppData)
	known(windows.FOLDERID_RoamingAppData, lockAppData)
	known(windows.FOLDERID_LocalAppDataLow, lockAppData)
	for _, f := range personal {
		if p, err := windows.KnownFolderPath(f.id, 0); err == nil {
			g.self[norm(p)] = true
			g.self[norm(realPath(p))] = true
		}
	}
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Profile, windows.FOLDERID_UserProfiles,
		windows.FOLDERID_Public, windows.FOLDERID_SavedGames, windows.FOLDERID_Contacts, windows.FOLDERID_Favorites} {
		if p, err := windows.KnownFolderPath(id, 0); err == nil {
			g.self[norm(p)] = true
		}
	}
	for _, v := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if p := os.Getenv(v); p != "" {
			g.self[norm(p)] = true
			g.synced = append(g.synced, norm(p))
		}
	}
	return g
}

// onShellThread runs f on a thread set up for Windows shell calls.
func onShellThread(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread() // never unlocked: the thread ends with this goroutine
		if windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE) == nil {
			defer windows.CoUninitialize()
		}
		f()
	}()
	<-done
}

// ---- Recycle Bin ----

// recycles reports why a drive cannot take something into its Recycle Bin. Windows
// would delete such files for good, so they are refused instead.
func recycles(path string, size int64) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "Name can't be handled"
	}
	var root [windows.MAX_PATH + 1]uint16
	if windows.GetVolumePathName(p, &root[0], uint32(len(root))) != nil {
		return "Could not find its drive"
	}
	if windows.GetDriveType(&root[0]) != windows.DRIVE_FIXED {
		return "This drive has no Recycle Bin, so it could not be undone"
	}
	const base = `Software\Microsoft\Windows\CurrentVersion\`
	if k, err := registry.OpenKey(registry.CURRENT_USER, base+`Policies\Explorer`, registry.QUERY_VALUE); err == nil {
		v, _, err := k.GetIntegerValue("NoRecycleFiles")
		k.Close()
		if err == nil && v != 0 {
			return "The Recycle Bin is turned off on this PC"
		}
	}
	var vol [64]uint16
	if windows.GetVolumeNameForVolumeMountPoint(&root[0], &vol[0], uint32(len(vol))) != nil {
		return ""
	}
	name := windows.UTF16ToString(vol[:])
	i, j := strings.IndexByte(name, '{'), strings.IndexByte(name, '}')
	if i < 0 || j < i {
		return ""
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, base+`Explorer\BitBucket\Volume\`+name[i:j+1], registry.QUERY_VALUE)
	if err != nil {
		return "" // never customised: the defaults recycle
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("NukeOnDelete"); err == nil && v != 0 {
		return "The Recycle Bin is turned off for this drive"
	}
	if v, _, err := k.GetIntegerValue("MaxCapacity"); err == nil && v > 0 && uint64(size) > v<<20 {
		return "Too big for the Recycle Bin on this drive"
	}
	return ""
}

// longest is the length of the longest path in the tree, counted the way Windows does.
func (s *store) longest() int {
	most := 0
	lens := make([]int, len(s.nodes))
	for i := 1; i < len(s.nodes); i++ {
		n := &s.nodes[i]
		lens[i] = len(utf16.Encode([]rune(n.name)))
		if n.parent > 0 {
			lens[i] += lens[n.parent] + 1
		}
		most = max(most, lens[i])
	}
	return most
}

func trashCheck(path string, size int64, tree *store) string {
	// The shell call cannot take long paths, and quietly drops trailing dots and
	// spaces, which could point it at a different file.
	if len(windows.StringToUTF16(path)) > windows.MAX_PATH {
		return "Path is too long for the Recycle Bin"
	}
	if tree != nil && tree.longest() >= windows.MAX_PATH {
		return "Something in it has a path too long for the Recycle Bin"
	}
	for _, part := range strings.Split(path[len(filepath.VolumeName(path)):], `\`) {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return "Name can't be handled safely"
		}
	}
	if why := recycles(path, size); why != "" {
		return why
	}
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return "Name can't be handled"
	}
	h, err := windows.CreateFile(p, windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	switch {
	case err == windows.ERROR_SHARING_VIOLATION:
		return "Open in another program"
	case err == windows.ERROR_ACCESS_DENIED:
		return "Windows won't let you delete it"
	case err != nil:
		return "Could not be opened"
	}
	windows.CloseHandle(h)
	return ""
}

type shFileOp struct {
	hwnd      uintptr
	op        uint32
	from, to  *uint16
	flags     uint16
	aborted   int32
	mappings  uintptr
	progTitle *uint16
}

const (
	foDelete           = 3
	fofSilent          = 0x0004
	fofNoConfirmation  = 0x0010
	fofAllowUndo       = 0x0040
	fofWantNukeWarning = 0x4000
)

func recycle(paths []string) uintptr {
	var from []uint16
	for _, p := range paths {
		from = append(from, windows.StringToUTF16(p)...) // each one ends in a zero
	}
	from = append(from, 0)
	op := shFileOp{hwnd: mainWindow.Load(), op: foDelete, from: &from[0],
		// Should anything slip past the checks above, Windows itself asks before
		// deleting for good.
		flags: fofAllowUndo | fofNoConfirmation | fofSilent | fofWantNukeWarning}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)
	return r
}

func gone(path string) bool {
	_, err := lookup(path)
	return errors.Is(err, os.ErrNotExist)
}

func trashPaths(items []trashItem) []string {
	errs := make([]string, len(items))
	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.path
	}
	onShellThread(func() {
		recycle(paths)
		for i, p := range paths {
			if gone(p) {
				continue
			}
			recycle([]string{p}) // one bad file stops a whole batch, so retry alone
			if !gone(p) {
				errs[i] = "Windows could not move it"
			}
		}
	})
	return errs
}

// ---- Explorer and dialogs ----

func explorer(args string) error {
	c := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"))
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: "explorer.exe " + args}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func reveal(path string) error { return explorer(`/select,"` + path + `"`) }
func openBin() error           { return explorer("shell:RecycleBinFolder") }
func hasPicker() bool          { return true }

type comObj struct{ vtbl *[32]uintptr }

func (o *comObj) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func pickFolder() (path string, err error) {
	onShellThread(func() {
		clsid := windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
		iid := windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
		var dlg *comObj
		if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1,
			uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dlg))); r != 0 || dlg == nil {
			err = errors.New("could not open the folder picker")
			return
		}
		defer dlg.call(2)
		const pickFolders, forceFileSystem = 0x20, 0x40
		dlg.call(9, pickFolders|forceFileSystem)
		title, _ := windows.UTF16PtrFromString("Choose a folder to X-ray")
		dlg.call(17, uintptr(unsafe.Pointer(title)))
		if dlg.call(3, mainWindow.Load()) != 0 {
			return // cancelled
		}
		var item *comObj
		if dlg.call(20, uintptr(unsafe.Pointer(&item))) != 0 || item == nil {
			return
		}
		defer item.call(2)
		var s *uint16
		if item.call(5, 0x80058000, uintptr(unsafe.Pointer(&s))) == 0 && s != nil {
			path = windows.UTF16PtrToString(s)
			windows.CoTaskMemFree(unsafe.Pointer(s))
		}
	})
	return
}
