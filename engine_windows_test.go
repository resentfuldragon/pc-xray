package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func noWindowHere() string {
	if windows.NewLazySystemDLL("ntdll.dll").NewProc("wine_get_version").Find() == nil {
		return "Wine can't run the web view"
	}
	if err := loadLoader(os.TempDir()); err != nil {
		return err.Error()
	}
	if v, err := webviewloader.GetInstalledVersion(); err != nil || v == "" {
		return "WebView2 is not installed"
	}
	return ""
}

func closeWindowForTest() {
	const wmClose = 0x10
	moduser32.NewProc("PostMessageW").Call(mainWindow.Load(), wmClose, 0, 0)
}

func linkFolder(to, link string) { exec.Command("cmd", "/c", "mklink", "/J", link, to).Run() }

func trashFilesForTest() string { return "" }

// inRecycleBin looks through the bin of the drive the home folder is on.
func inRecycleBin(home string, want []byte) bool {
	list, _ := filepath.Glob(filepath.VolumeName(home) + `\$Recycle.Bin\*\$R*`)
	return slices.ContainsFunc(list, func(p string) bool {
		b, _ := os.ReadFile(p)
		return bytes.Equal(b, want)
	})
}

func TestRefusesWhatCannotBeUndone(t *testing.T) {
	d := box(t)
	p := put(t, filepath.Join(d, "a.bin"), noise(1, 100))
	if why := trashCheck(p, 100, nil); why != "" {
		t.Fatal("plain file refused:", why)
	}
	// Held open by another program without delete sharing.
	u, _ := windows.UTF16PtrFromString(p)
	h, err := windows.CreateFile(u, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if why := trashCheck(p, 100, nil); !strings.Contains(why, "another program") {
		t.Error("open file:", why)
	}
	windows.CloseHandle(h)
	if why := trashCheck(d+`\bad.`, 1, nil); why == "" {
		t.Error("trailing dot accepted")
	}
	if why := trashCheck(d+`\`+strings.Repeat("x", 250), 1, nil); !strings.Contains(why, "too long") {
		t.Error("long path:", why)
	}
	// Recycle Bin settings for the drive.
	var vol [64]uint16
	root, _ := windows.UTF16PtrFromString(filepath.VolumeName(p) + `\`)
	if err := windows.GetVolumeNameForVolumeMountPoint(root, &vol[0], 64); err != nil {
		t.Skip("no volume name:", err)
	}
	name := windows.UTF16ToString(vol[:])
	key := `Software\Microsoft\Windows\CurrentVersion\Explorer\BitBucket\Volume\` + name[strings.IndexByte(name, '{'):strings.IndexByte(name, '}')+1]
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, key)
	defer k.Close()
	k.SetDWordValue("MaxCapacity", 1)
	if why := trashCheck(p, 2<<20, nil); !strings.Contains(why, "Too big") {
		t.Error("over the bin's size:", why)
	}
	if why := trashCheck(p, 100, nil); why != "" {
		t.Error("small file refused:", why)
	}
	k.SetDWordValue("NukeOnDelete", 1)
	if why := trashCheck(p, 100, nil); !strings.Contains(why, "turned off") {
		t.Error("bin turned off:", why)
	}
}

func TestFolderWithLongPathsInside(t *testing.T) {
	d := box(t)
	deep := d + strings.Repeat(`\`+strings.Repeat("y", 60), 4)
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, deep+`\x.bin`, noise(1, 10))
	sc := scanAll(t, d)
	top := d + `\` + strings.Repeat("y", 60)
	sc.mark(sc.find(t, top), true, fromSpace)
	if res := sc.trashNow(t); res.Moved != 0 || !strings.Contains(res.Failed[0].Why, "too long") {
		t.Errorf("moved %d, %v", res.Moved, res.Failed)
	}
}

func TestNamesWindowsTripsOver(t *testing.T) {
	d := box(t)
	// Written with the raw path, since the usual calls drop the dot.
	u, _ := windows.UTF16PtrFromString(longPath(d + `\notes.`))
	h, err := windows.CreateFile(u, windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS, 0, 0)
	if err != nil {
		t.Skip(err)
	}
	windows.CloseHandle(h)
	defer windows.DeleteFile(u)
	sc := scanAll(t, d)
	if why := sc.mark(sc.find(t, d+`\notes.`), true, fromSpace); why != "denied" {
		t.Errorf("mark: %q", why)
	}
}
