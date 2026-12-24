package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/ebitengine/purego"
)

func noWindowHere() string {
	if loadGTK() != nil {
		return "no display or no GTK"
	}
	for _, lib := range webkits {
		if _, err := purego.Dlopen(lib, purego.RTLD_NOW); err == nil {
			return ""
		}
	}
	return "WebKitGTK is not installed"
}

func closeWindowForTest() {
	exec.Command("pkill", "-P", strconv.Itoa(os.Getpid()), "-f", "--", "-window").Run()
}

func linkFolder(to, link string) { os.Symlink(to, link) }

func trashFilesForTest() string        { return homeTrash() + "/files" }
func inRecycleBin(string, []byte) bool { return false }

func TestPlacesInsideSystemFolders(t *testing.T) {
	ms := []mount{
		{"8:1", "/", "/", "ext4", "/dev/sda1"},
		{"8:2", "/", "/boot/efi", "vfat", "/dev/sda2"},
		{"8:3", "/home", "/var/home", "btrfs", "/dev/sda3"},
		{"8:17", "/", "/run/media/me/STICK", "exfat", "/dev/sdb1"},
		{"0:50", "/", "/var/home/me/nas", "fuse.sshfs", "me@nas:"},
	}
	g := guardFor("/var/home/me", ms)
	for p, want := range map[string]uint8{
		"/run/media/me/STICK": lockNone, "/run/media/me/STICK/photos": lockNone,
		"/var/home/me/Pictures/2020": lockNone, "/var/home/me/.config/x": lockAppData,
		"/run/user": lockSystem, "/var/lib": lockSystem, "/boot/efi/EFI": lockSystem,
	} {
		if got, _ := g.classifyRoot(p); got != want {
			t.Errorf("%s: %q, want %q", p, lockNames[got], lockNames[want])
		}
	}
	if !g.skip["/var/home/me/nas"] {
		t.Error("the network folder would be scanned")
	}
	if !mountedIn("/var/home/me", ms) || !mountedIn("/var/home/me/nas", ms) || mountedIn("/var/home/me/na", ms) {
		t.Error("attached folders are not recognised")
	}
}

// The scan sees a system folder first and the user's files further down.
func TestOpenPlacesReachedFromAbove(t *testing.T) {
	d := box(t)
	put(t, filepath.Join(d, "var", "lib", "x"), noise(1, 10))
	put(t, filepath.Join(d, "var", "home", "me", "film.mp4"), noise(2, 10))
	os.MkdirAll(filepath.Join(d, "var", "home", "me", "nas"), 0o755)
	g := newGuard()
	g.inherit[norm(d+"/var")] = lockSystem
	g.open[norm(d+"/var/home")] = true
	g.self[norm(d+"/var/home")] = true
	g.skip[d+"/var/home/me/nas"] = true
	s := walk(t.Context(), g, []string{d}, 2, new(walkStats))
	want := map[string]uint8{"/var": lockSystem, "/var/lib/x": lockSystem, "/var/home": lockUserDir, "/var/home/me/film.mp4": lockNone, "/var/home/me": lockHolds}
	for i := range s.nodes {
		p := s.path(int32(i))
		if len(p) <= len(d) {
			continue
		}
		if w, ok := want[p[len(d):]]; ok {
			delete(want, p[len(d):])
			if got := s.lockOf(int32(i)); got != w {
				t.Errorf("%s: %q, want %q", p[len(d):], lockNames[got], lockNames[w])
			}
		}
	}
	if len(want) != 0 {
		t.Error("not scanned:", want)
	}
}

func TestUpperAndLowerCaseFoldersDiffer(t *testing.T) {
	d := box(t)
	os.Mkdir(d+"/Case", 0o755)
	os.Mkdir(d+"/case", 0o755)
	if roots, _ := cleanRoots([]string{d + "/Case", d + "/case"}); len(roots) != 2 {
		t.Error(roots)
	}
}
