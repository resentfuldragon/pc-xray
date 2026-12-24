//go:build linux

package main

import (
	"bufio"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type disk struct {
	Path  string `json:"path"`
	Label string `json:"label"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	Usb   bool   `json:"usb"`
}

type mount struct{ dev, root, path, fs, source string }

var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "btrfs": true, "xfs": true, "f2fs": true,
	"zfs": true, "bcachefs": true, "jfs": true, "reiserfs": true, "ntfs": true, "ntfs3": true, "fuseblk": true,
	"vfat": true, "exfat": true, "hfsplus": true, "apfs": true, "overlay": true}

func mounts() []mount {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	defer f.Close()
	un := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var out []mount
	for sc := bufio.NewScanner(f); sc.Scan(); {
		left, right, ok := strings.Cut(sc.Text(), " - ")
		a, b := strings.Fields(left), strings.Fields(right)
		if ok && len(a) >= 5 && len(b) >= 2 {
			out = append(out, mount{a[2], un.Replace(a[3]), un.Replace(a[4]), b[0], un.Replace(b[1])})
		}
	}
	return out
}

// Fedora Silverblue, Bazzite and similar keep home folders here.
const movedHomes = "/var/home"

func userDisk(m mount) bool {
	if !realFS[m.fs] {
		return false
	}
	if m.path == movedHomes {
		return true
	}
	for _, p := range []string{"/boot", "/efi", "/snap", "/opt", "/var", "/etc", "/usr", "/run/credentials", "/nix", "/proc", "/sys", "/dev", "/root"} {
		if m.path == p || strings.HasPrefix(m.path, p+"/") {
			return false
		}
	}
	return true
}

func listDisks() []disk {
	out := []disk{}
	seen := map[string]bool{}
	for _, m := range mounts() {
		var st syscall.Statfs_t
		if !userDisk(m) || syscall.Statfs(m.path, &st) != nil || st.Blocks == 0 {
			continue
		}
		if fi, err := os.Stat(m.path); err != nil || !fi.IsDir() {
			continue
		}
		// Subvolumes of one disk share its space; show the first, except /home.
		if seen[m.source] && m.path != "/home" && m.path != movedHomes {
			continue
		}
		seen[m.source] = true
		label := filepath.Base(m.path)
		if m.path == "/" {
			label = "System"
		}
		out = append(out, disk{m.path, label, st.Blocks * uint64(st.Bsize), st.Bavail * uint64(st.Bsize),
			strings.HasPrefix(m.path, "/media/") || strings.HasPrefix(m.path, "/run/media/")})
	}
	return out
}

type place struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func userDirs() []place {
	home := homeDir()
	dirs := []place{{"Downloads", home + "/Downloads"}, {"Pictures", home + "/Pictures"}, {"Videos", home + "/Videos"},
		{"Documents", home + "/Documents"}, {"Desktop", home + "/Desktop"}, {"Music", home + "/Music"}}
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		conf = home + "/.config"
	}
	keys := map[string]int{"XDG_DOWNLOAD_DIR": 0, "XDG_PICTURES_DIR": 1, "XDG_VIDEOS_DIR": 2, "XDG_DOCUMENTS_DIR": 3, "XDG_DESKTOP_DIR": 4, "XDG_MUSIC_DIR": 5}
	b, _ := os.ReadFile(conf + "/user-dirs.dirs")
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if i, known := keys[k]; ok && known {
			dirs[i].Path = strings.Replace(strings.Trim(v, `"`), "$HOME", home, 1)
		}
	}
	return dirs
}

func listPlaces() []place {
	home := homeDir()
	out := []place{{"Home", home}}
	for _, d := range userDirs() {
		if fi, err := os.Stat(d.Path); err == nil && fi.IsDir() && filepath.Clean(d.Path) != home {
			out = append(out, d)
		}
	}
	return out
}

func newGuard() *guard { return guardFor(realPath(homeDir()), mounts()) }

func guardFor(home string, ms []mount) *guard {
	g := &guard{inherit: map[string]uint8{}, self: map[string]bool{"/home": true, "/media": true, "/mnt": true, "/run/media": true, movedHomes: true},
		skip: map[string]bool{}, open: map[string]bool{"/run/media": true, movedHomes: true}, home: norm(home)}
	g.self[norm(home)] = true
	for _, d := range userDirs() {
		g.self[norm(d.Path)] = true
		g.self[norm(realPath(d.Path))] = true
	}
	first := map[string]bool{}
	for _, m := range ms {
		if m.path == "/" {
			first[m.dev+m.root] = true
			continue
		}
		// Stay out of virtual and network file systems, and out of a second view
		// of something already mounted elsewhere.
		if !realFS[m.fs] || first[m.dev+m.root] {
			g.skip[m.path] = true
		} else {
			g.self[norm(m.path)] = true
		}
		first[m.dev+m.root] = true
	}
	for _, p := range []string{"/proc", "/sys", "/dev", "/run"} {
		g.skip[p] = true
	}
	return g
}

// ---- Trash, following the freedesktop.org trash specification ----

func devOf(path string) (uint64, bool) {
	var st syscall.Stat_t
	if syscall.Lstat(path, &st) != nil {
		return 0, false
	}
	return uint64(st.Dev), true
}

func homeTrash() string {
	d := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(d) {
		d = homeDir() + "/.local/share"
	}
	return d + "/Trash"
}

// trashDirFor finds the Trash on the same disk as path, so moving there is a rename
// and never a copy. base is what stored paths are relative to.
func trashDirFor(path string) (dir, base string, err error) {
	dev, ok := devOf(path)
	if !ok {
		return "", "", os.ErrNotExist
	}
	ht := homeTrash()
	if os.MkdirAll(ht, 0o700) == nil {
		if hd, ok := devOf(ht); ok && hd == dev {
			return ht, "", nil
		}
	}
	top := filepath.Dir(path)
	for top != "/" {
		if d, ok := devOf(filepath.Dir(top)); !ok || d != dev {
			break
		}
		top = filepath.Dir(top)
	}
	uid := strconv.Itoa(os.Getuid())
	if fi, err := os.Lstat(filepath.Join(top, ".Trash")); err == nil && fi.IsDir() && fi.Mode()&os.ModeSticky != 0 {
		d := filepath.Join(top, ".Trash", uid)
		if os.Mkdir(d, 0o700) == nil || isOwnDir(d) {
			return d, top, nil
		}
	}
	d := filepath.Join(top, ".Trash-"+uid)
	if os.Mkdir(d, 0o700) == nil || isOwnDir(d) {
		return d, top, nil
	}
	return "", "", errors.New("no trash on this disk")
}

func isOwnDir(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

// mountedIn reports whether another file system is attached at or below a path.
// Moving the folder would carry it into the Trash, and emptying that would then
// delete what is on the other side.
func mountedIn(path string, ms []mount) bool {
	return slices.ContainsFunc(ms, func(m mount) bool { return m.path == path || strings.HasPrefix(m.path, path+"/") })
}

func trashCheck(path string, size int64, tree *store) string {
	if tree != nil && mountedIn(path, mounts()) {
		return "Another disk or network folder is attached inside it"
	}
	const wok, xok = 2, 1
	if syscall.Access(filepath.Dir(path), wok|xok) != nil {
		return "You don't have permission to delete it"
	}
	if _, _, err := trashDirFor(path); err != nil {
		return "This disk has no Trash, so it could not be undone"
	}
	return ""
}

func trashPaths(items []trashItem) []string {
	errs := make([]string, len(items))
	for i, it := range items {
		if err := trashOne(it.path); err != nil {
			errs[i] = "Could not be moved to the Trash"
		}
	}
	return errs
}

func trashOne(path string) error {
	dir, base, err := trashDirFor(path)
	if err != nil {
		return err
	}
	for _, d := range []string{dir + "/files", dir + "/info"} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	stored := path
	if base != "" {
		if stored, err = filepath.Rel(base, path); err != nil {
			return err
		}
	}
	info := "[Trash Info]\nPath=" + (&url.URL{Path: stored}).EscapedPath() +
		"\nDeletionDate=" + time.Now().Format("2006-01-02T15:04:05") + "\n"
	name := filepath.Base(path)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if len(ext) > 40 {
		stem, ext = name, ""
	}
	if len(stem) > 180 { // room for the counter and ".trashinfo" within 255 bytes
		stem = strings.ToValidUTF8(stem[:180], "")
	}
	for n := 1; n < 100000; n++ {
		t := stem + ext
		if n > 1 {
			t = fmt.Sprintf("%s.%d%s", stem, n, ext)
		}
		if _, err := os.Lstat(filepath.Join(dir, "files", t)); err == nil {
			continue
		}
		// Creating the info file first reserves the name.
		ip := filepath.Join(dir, "info", t+".trashinfo")
		f, err := os.OpenFile(ip, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = f.WriteString(info)
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Rename(path, filepath.Join(dir, "files", t))
		}
		if err != nil {
			os.Remove(ip)
		}
		return err
	}
	return errors.New("trash is full of the same name")
}

// ---- file manager and dialogs ----

func start(name string, args ...string) error {
	c := exec.Command(name, args...)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func reveal(path string) error {
	u := (&url.URL{Scheme: "file", Path: path}).String()
	c := exec.Command("dbus-send", "--session", "--print-reply", "--dest=org.freedesktop.FileManager1", "--type=method_call",
		"/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems",
		"array:string:"+strings.ReplaceAll(u, ",", "%2C"), "string:")
	if c.Run() == nil {
		return nil
	}
	return start("xdg-open", filepath.Dir(path))
}

func openBin() error {
	if _, err := exec.LookPath("gio"); err == nil {
		if exec.Command("gio", "open", "trash:///").Run() == nil {
			return nil
		}
	}
	return start("xdg-open", "trash:///")
}

func hasPicker() bool {
	for _, n := range []string{"zenity", "kdialog"} {
		if _, err := exec.LookPath(n); err == nil {
			return true
		}
	}
	return loadGTK() == nil
}

func pickFolder() (string, error) {
	self, _ := os.Executable()
	tries := [][]string{
		{"kdialog", "--title", "Choose a folder to X-ray", "--getexistingdirectory", homeDir()},
		{"zenity", "--file-selection", "--directory", "--title=Choose a folder to X-ray"},
		{self, "-pick"},
	}
	if !strings.Contains(strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP")), "KDE") {
		tries[0], tries[1] = tries[1], tries[0]
	}
	for _, t := range tries {
		if _, err := exec.LookPath(t[0]); err != nil {
			continue
		}
		out, err := exec.Command(t[0], t[1:]...).Output()
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return "", nil // cancelled
		}
		if err == nil {
			return strings.TrimRight(string(out), "\n"), nil
		}
	}
	return "", errors.New("no folder picker")
}
