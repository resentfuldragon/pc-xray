package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gen2brain/h265/heic"
)

// box is a scratch folder inside the user's own files, where deleting is allowed.
func box(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp(homeForTest(t), "xray-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func homeForTest(t *testing.T) string {
	h, err := os.UserHomeDir()
	if err != nil {
		if h = os.Getenv("XRAY_TEST_HOME"); h == "" {
			t.Fatal(err)
		}
	}
	return h
}

func put(t *testing.T, p string, b []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func noise(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

func scanAll(t *testing.T, roots ...string) *scan {
	t.Helper()
	sc := startScan(newGuard(), roots, 1)
	for end := time.Now().Add(60 * time.Second); ; {
		if sc.ready.Load() && sc.dupPr.state.Load() == stDone && sc.blurPr.state.Load() == stDone {
			return sc
		}
		if time.Now().After(end) {
			t.Fatal("scan did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (sc *scan) find(t *testing.T, p string) int32 {
	t.Helper()
	for i := range sc.s.nodes {
		if sc.s.path(int32(i)) == p {
			return int32(i)
		}
	}
	t.Fatalf("%s is not in the scan", p)
	return 0
}

func (sc *scan) trashNow(t *testing.T) *trashState {
	t.Helper()
	if !sc.runTrash() {
		t.Fatal("trash did not start")
	}
	for sc.busy() {
		time.Sleep(5 * time.Millisecond)
	}
	return &sc.trash
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestTreeTotals(t *testing.T) {
	d := box(t)
	put(t, filepath.Join(d, "a", "one.mp4"), noise(1, 3000))
	put(t, filepath.Join(d, "a", "b", "two.jpg"), noise(2, 500))
	put(t, filepath.Join(d, "a", "b", "Ünï — 写真.txt"), noise(3, 41))
	put(t, filepath.Join(d, "top.zip"), noise(4, 7))
	os.Symlink(d, filepath.Join(d, "a", "loop")) // must not be followed
	sc := scanAll(t, d)
	s := sc.s
	if s.nodes[0].size != 3548 || s.dirs[0].files != 4 {
		t.Fatalf("total %d in %d files", s.nodes[0].size, s.dirs[0].files)
	}
	a := sc.find(t, filepath.Join(d, "a"))
	if s.nodes[a].size != 3541 || s.dir(a).kinds[kindVideo] != 3000 || s.dir(a).kinds[kindPhoto] != 500 {
		t.Fatalf("folder a: %d %v", s.nodes[a].size, s.dir(a).kinds)
	}
	sc.find(t, filepath.Join(d, "a", "b", "Ünï — 写真.txt"))
	if got := biggest(s, 0, -1, 2); len(got) != 2 || s.nodes[got[0]].name != "one.mp4" || s.nodes[got[1]].name != "two.jpg" {
		t.Fatal("biggest files are wrong")
	}
}

func TestDuplicates(t *testing.T) {
	d := box(t)
	big := noise(10, 300_000)
	put(t, filepath.Join(d, "keep", "film.mp4"), big)
	put(t, filepath.Join(d, "Downloads", "film (1).mp4"), big)
	put(t, filepath.Join(d, "other", "clip.bin"), big)
	// Same size, same samples, different byte in a part only a full read sees.
	sly := bytes.Clone(big)
	sly[50_000] ^= 1
	put(t, filepath.Join(d, "other", "sly.mp4"), sly)
	small := noise(11, 900)
	put(t, filepath.Join(d, "s1.txt"), small)
	put(t, filepath.Join(d, "s2.txt"), small)
	put(t, filepath.Join(d, "e1.txt"), nil)
	put(t, filepath.Join(d, "e2.txt"), nil)
	// A program folder is recognised by its DLL and left out.
	put(t, filepath.Join(d, "Tool", "core.dll"), noise(12, 10))
	put(t, filepath.Join(d, "Tool", "data", "film.mp4"), big)
	os.Link(filepath.Join(d, "keep", "film.mp4"), filepath.Join(d, "keep", "hardlink.mp4"))
	sc := scanAll(t, d)
	if len(sc.groups) != 2 {
		t.Fatalf("%d groups, want 2", len(sc.groups))
	}
	g := sc.groups[0]
	if g.size != 300_000 || len(g.ids) != 3 {
		t.Fatalf("group: size %d, %d copies", g.size, len(g.ids))
	}
	for _, id := range g.ids {
		if p := sc.s.path(id); strings.Contains(p, "sly") || strings.Contains(p, "Tool") {
			t.Fatal("wrong file in group:", p)
		}
	}
	sc.pickDuplicates("best", -1)
	if left := sc.unmarkedCopies(0); len(left) != 1 || strings.Contains(sc.s.path(left[0]), "Downloads") {
		t.Fatal("kept the wrong copy")
	}
	// The last copy can't be picked from the duplicates page.
	if why := sc.mark(sc.unmarkedCopies(0)[0], true, fromDups); why != "last" {
		t.Fatalf("last copy: %q", why)
	}
}

func TestTrashIsCareful(t *testing.T) {
	d := box(t)
	same := noise(20, 80_000)
	keep := put(t, filepath.Join(d, "a", "photo.dat"), same)
	extra := put(t, filepath.Join(d, "b", "photo - Copy.dat"), same)
	changed := put(t, filepath.Join(d, "changed.bin"), noise(21, 1000))
	plain := put(t, filepath.Join(d, "old stuff", "plain, file & co's.bin"), noise(22, 2000))
	put(t, filepath.Join(d, "grown", "x.bin"), noise(23, 100))
	put(t, filepath.Join(d, "folder", "in", "x.bin"), noise(24, 100))
	pair := noise(25, 70_000)
	pairKeep := put(t, filepath.Join(d, "pair1.dat"), pair)
	pairGo := put(t, filepath.Join(d, "pair2.dat"), pair)
	sc := scanAll(t, d)
	mark := func(p, src string) {
		t.Helper()
		if why := sc.mark(sc.find(t, p), true, src); why != "" {
			t.Fatalf("mark %s: %s", p, why)
		}
	}
	mark(extra, fromDups)
	mark(changed, fromSpace)
	mark(plain, fromSpace)
	mark(filepath.Join(d, "grown"), fromSpace)
	mark(filepath.Join(d, "folder"), fromSpace)
	mark(filepath.Join(d, "folder", "in", "x.bin"), fromSpace) // already inside a marked folder
	mark(pairGo, fromDups)
	if n := sc.markTotals()["count"]; n != 6 {
		t.Fatalf("%v items picked, want 6", n)
	}
	put(t, changed, noise(26, 1001))
	put(t, filepath.Join(d, "grown", "new.bin"), noise(27, 5))
	put(t, pairKeep, noise(28, 70_001)) // the copy being kept is no longer a copy
	before := sc.s.nodes[0].size
	res := sc.trashNow(t)
	why := map[string]string{}
	for _, f := range res.Failed {
		why[filepath.Base(f.Path)] = f.Why
	}
	if res.Moved != 3 || res.FailedCount != 3 {
		t.Fatalf("moved %d, failed %v", res.Moved, why)
	}
	for _, p := range []string{extra, plain, filepath.Join(d, "folder")} {
		if exists(p) {
			t.Error("still there:", p)
		}
	}
	for _, p := range []string{keep, changed, filepath.Join(d, "grown", "x.bin"), filepath.Join(d, "grown", "new.bin"), pairKeep, pairGo} {
		if !exists(p) {
			t.Error("should not have been touched:", p)
		}
	}
	if !strings.Contains(why["pair2.dat"], "copy you are keeping") {
		t.Errorf("pair2: %q", why["pair2.dat"])
	}
	if got := before - sc.s.nodes[0].size; got != 82_100 || res.MovedSize != 82_100 {
		t.Errorf("sizes: tree lost %d, reported %d", got, res.MovedSize)
	}
	// It really is in the Trash, contents intact.
	if !foundInTrash(t, "plain, file & co's", noise(22, 2000)) {
		t.Error("the file is not in the Recycle Bin / Trash")
	}
}

// foundInTrash looks for a file by content. Wine keeps its Recycle Bin in the
// Linux Trash, whose location the test runner passes in.
func foundInTrash(t *testing.T, name string, want []byte) bool {
	dir := os.Getenv("XRAY_TEST_TRASH")
	if dir == "" {
		if runtime.GOOS == "windows" {
			return inRecycleBin(homeForTest(t), want)
		}
		dir = trashFilesForTest()
	}
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if strings.HasPrefix(e.Name(), name) {
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			if bytes.Equal(b, want) {
				return true
			}
		}
	}
	return false
}

func TestProtection(t *testing.T) {
	g := newGuard()
	type c struct {
		p    string
		lock uint8 // on the folder itself
		in   bool  // and on what is inside
	}
	var cases []c
	if runtime.GOOS == "windows" {
		home := homeForTest(t)
		cases = []c{{`C:\Windows`, lockSystem, true}, {`C:\windows\Temp`, lockSystem, true}, {`C:\Program Files (x86)\Foo`, lockApps, true},
			{`C:\ProgramData`, lockApps, true}, {`D:\$RECYCLE.BIN`, lockSystem, true}, {`C:\Users`, lockUserDir, false},
			{`C:\Users\someone`, lockUserDir, false}, {`C:\Users\someone\AppData\Local\Temp`, lockAppData, true},
			{`D:\Games\SteamLibrary\steamapps\common\X`, lockLibrary, true}, {home + `\Documents`, lockUserDir, false},
			{home + `\Documents\Old`, lockNone, false}, {`C:\Users\someone\OneDrive - Work`, lockUserDir, false}, {`D:\Backup`, lockNone, false}, {`D:\Backup\Windows`, lockNone, false}}
	} else {
		home := homeForTest(t)
		cases = []c{{"/usr/share", lockSystem, true}, {"/etc", lockSystem, true}, {"/opt/x", lockApps, true}, {"/home", lockUserDir, false},
			{"/home/someone", lockUserDir, false}, {home, lockUserDir, false}, {home + "/.config/x", lockAppData, true},
			{home + "/Documents/old", lockNone, false}, {"/data/steamapps/common", lockLibrary, true}, {"/data/usr", lockNone, false}}
	}
	for _, x := range cases {
		inh, _ := g.classifyRoot(x.p)
		self, _, _ := g.classify(x.p, filepath.Base(x.p))
		got := self
		if inh != lockNone {
			got = inh
		}
		if got != x.lock || (inh != lockNone) != x.in {
			t.Errorf("%s: lock %s inside=%v, want %s %v", x.p, lockNames[got], inh != lockNone, lockNames[x.lock], x.in)
		}
	}
}

func TestPickOneKindOnly(t *testing.T) {
	d := box(t)
	for name, seed := range map[string]int64{"a.mp3": 1, "b.mp3": 1, "a.zip": 2, "b.zip": 2} {
		put(t, filepath.Join(d, name), noise(seed, 5000))
	}
	sc := scanAll(t, d)
	sc.pickDuplicates("best", int(kindAudio))
	for id := range sc.marks {
		if n := sc.s.nodes[id].name; !strings.HasSuffix(n, ".mp3") {
			t.Error("marked outside the chosen kind:", n)
		}
	}
	if len(sc.marks) != 1 {
		t.Errorf("%d marks, want 1", len(sc.marks))
	}
}

func TestWarnsWhenFoldersHoldEveryCopy(t *testing.T) {
	d := box(t)
	put(t, filepath.Join(d, "one", "film.mp4"), noise(1, 5000))
	put(t, filepath.Join(d, "two", "film.mp4"), noise(1, 5000))
	sc := scanAll(t, d)
	sc.mark(sc.find(t, filepath.Join(d, "one")), true, fromSpace)
	if n := sc.allMarked(); n != 0 {
		t.Fatalf("one folder marked: %d files said to be lost", n)
	}
	sc.mark(sc.find(t, filepath.Join(d, "two")), true, fromSpace)
	if n := sc.allMarked(); n != 1 {
		t.Fatalf("both folders marked: %d files said to be lost, want 1", n)
	}
}

func TestRootsAreJudgedByWhereTheyAre(t *testing.T) {
	d := box(t)
	inside := filepath.Join(d, "steamapps", "common")
	os.MkdirAll(inside, 0o755)
	put(t, filepath.Join(inside, "x.pak"), noise(1, 10))
	link := filepath.Join(d, "shortcut")
	linkFolder(inside, link)
	if _, err := os.Stat(link); err != nil {
		t.Skip("links do not work here:", err)
	}
	roots, bad := cleanRoots([]string{link})
	if bad != "" || len(roots) != 1 {
		t.Fatal(roots, bad)
	}
	sc := scanAll(t, roots...)
	if why := sc.mark(sc.find(t, filepath.Join(roots[0], "x.pak")), true, fromSpace); why != "library" {
		t.Errorf("a link got around the protection: %q", why)
	}
	if roots, _ := cleanRoots([]string{d, filepath.Join(d, "steamapps")}); len(roots) != 1 {
		t.Error("nested folders scanned twice:", roots)
	}
}

func TestHugeSizesInHeaders(t *testing.T) {
	// A TIFF that claims 4294967295 x 4294967295 pixels.
	b := []byte("II*\x00\x08\x00\x00\x00\x05\x00")
	for _, e := range [][3]uint32{{256, 4, 1<<32 - 1}, {257, 4, 1<<32 - 1}, {258, 3, 8}, {259, 3, 1}, {262, 3, 1}} {
		b = binary.LittleEndian.AppendUint16(b, uint16(e[0]))
		b = binary.LittleEndian.AppendUint16(b, uint16(e[1]))
		b = binary.LittleEndian.AppendUint32(b, 1)
		b = binary.LittleEndian.AppendUint32(b, e[2])
	}
	if _, _, err := loadImage(put(t, filepath.Join(box(t), "x.tif"), append(b, 0, 0, 0, 0)), 0); err == nil {
		t.Fatal("accepted")
	}
}

func FuzzOrientation(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if o := exifOrientation(b); o < 1 || o > 8 {
			t.Fatal(o)
		}
	})
}

func TestLockedInsideFolder(t *testing.T) {
	d := box(t)
	put(t, filepath.Join(d, "games", "steamapps", "common", "big.pak"), noise(1, 100))
	put(t, filepath.Join(d, "games", "notes.txt"), noise(2, 10))
	sc := scanAll(t, d)
	for p, want := range map[string]string{"games": "holds", "games/steamapps": "library", "games/steamapps/common/big.pak": "library", "games/notes.txt": "", "": "root"} {
		if got := sc.mark(sc.find(t, filepath.Join(d, filepath.FromSlash(p))), true, fromSpace); got != want {
			t.Errorf("%q: %q, want %q", p, got, want)
		}
	}
}

// ---- pictures ----

func scene(w, h int, blur float64, dx, dy float64) *image.RGBA {
	r := rand.New(rand.NewSource(5))
	src := make([]float64, w*h)
	for i := range src {
		src[i] = 120
	}
	for k := 0; k < 160; k++ {
		x, y, rw, rh, v := r.Intn(w), r.Intn(h), 20+r.Intn(120), 20+r.Intn(120), float64(r.Intn(256))
		for j := y; j < min(h, y+rh); j++ {
			for i := x; i < min(w, x+rw); i++ {
				src[j*w+i] = v
			}
		}
	}
	at := func(x, y int) float64 { return src[min(max(y, 0), h-1)*w+min(max(x, 0), w-1)] }
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	rad := int(math.Ceil(blur))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum, n := 0.0, 0.0
			if dx != 0 || dy != 0 {
				for s := -0.5; s <= 0.5; s += 0.04 {
					sum += at(x+int(math.Round(s*dx)), y+int(math.Round(s*dy)))
					n++
				}
			} else {
				for j := -rad; j <= rad; j++ {
					for i := -rad; i <= rad; i++ {
						if float64(i*i+j*j) <= blur*blur {
							sum += at(x+i, y+j)
							n++
						}
					}
				}
			}
			v := uint8(min(255, max(0, sum/n+float64(r.Intn(7)-3))))
			out.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	return out
}

func jpg(t *testing.T, m image.Image) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBlurryPhotos(t *testing.T) {
	d := box(t)
	put(t, filepath.Join(d, "sharp.jpg"), jpg(t, scene(1000, 700, 0, 0, 0)))
	put(t, filepath.Join(d, "defocused.jpg"), jpg(t, scene(1000, 700, 7, 0, 0)))
	put(t, filepath.Join(d, "shaken.jpg"), jpg(t, scene(1000, 700, 0, 26, 0)))
	put(t, filepath.Join(d, "broken.jpg"), noise(3, 60_000))
	put(t, filepath.Join(d, "cut off.jpg"), jpg(t, scene(1000, 700, 0, 0, 0))[:30_000])
	flat := image.NewGray(image.Rect(0, 0, 1000, 700))
	put(t, filepath.Join(d, "blank.jpg"), append(jpg(t, flat), make([]byte, 30_000)...))
	sc := scanAll(t, d)
	var got []string
	for _, h := range sc.hits {
		got = append(got, sc.s.nodes[h.id].name)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"defocused.jpg", "shaken.jpg"}) {
		t.Fatal("flagged:", got)
	}
	if b, err := sc.thumb(context.Background(), sc.hits[0].id, thumbSmall); err != nil || len(b) < 500 {
		t.Fatal("no thumbnail:", err)
	}
}

func TestHEICAndOrientation(t *testing.T) {
	var enc bytes.Buffer
	want := scene(1000, 700, 0, 0, 0)
	if err := heic.Encode(&enc, want, heic.EncodeOptions{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	img, _, err := loadImage(put(t, filepath.Join(box(t), "photo.HEIC"), enc.Bytes()), 0)
	if err != nil {
		t.Fatal(err)
	}
	if sc, ok := sharpness(shrink(img, blurLong, true)); !ok || blurLevel(sc) != 0 {
		t.Fatal("sharp HEIC scored", sc, ok)
	}
	for _, p := range []image.Point{{100, 100}, {500, 350}, {900, 600}} {
		a, _, _, _ := img.At(p.X, p.Y).RGBA()
		b, _, _, _ := want.At(p.X, p.Y).RGBA()
		if d := int(a>>8) - int(b>>8); d < -40 || d > 40 {
			t.Errorf("HEIC pixel %v is off by %d", p, d)
		}
	}
	// Orientation 6: stored on its side, shown turned a quarter clockwise.
	m := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			c := color.RGBA{0, 0, 255, 255}
			if x < 40 {
				c = color.RGBA{255, 0, 0, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	raw := jpg(t, m)
	exif := []byte("\xff\xe1\x00\x22Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	p := put(t, filepath.Join(box(t), "turned.jpg"), append(append(append([]byte{}, raw[:2]...), exif...), raw[2:]...))
	img, o, err := loadImage(p, 0)
	if err != nil || o != 6 {
		t.Fatal("orientation", o, err)
	}
	b, err := renderJPEG(img, o, 400, 90)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := jpeg.Decode(bytes.NewReader(b))
	if out.Bounds().Dx() != 40 || out.Bounds().Dy() != 80 {
		t.Fatal("not turned:", out.Bounds())
	}
	if r, _, bl, _ := out.At(20, 10).RGBA(); r < bl {
		t.Fatal("turned the wrong way")
	}
}

// ---- server ----

func TestServerRefusesStrangers(t *testing.T) {
	a := newApp()
	if _, err := a.listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	try := func(method, path, key, host, origin string) int {
		r, _ := http.NewRequest(method, "http://"+a.host+path, strings.NewReader("{}"))
		if key != "" {
			r.Header.Set("X-Key", key)
		}
		if host != "" {
			r.Host = host
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		res, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode == 200 && strings.HasPrefix(path, "/api") && !json.Valid(func() []byte { b := new(bytes.Buffer); b.ReadFrom(res.Body); return b.Bytes() }()) {
			t.Error("bad JSON from", path)
		}
		return res.StatusCode
	}
	for _, x := range []struct {
		m, p, k, h, o string
		want          int
	}{
		{"GET", "/api/status", a.key, "", "", 200},
		{"GET", "/api/status?k=" + a.key, "", "", "", 200},
		{"GET", "/api/status", "", "", "", 403},
		{"GET", "/api/status", "nope", "", "", 403},
		{"POST", "/api/stop?k=" + a.key, "", "", "", 403}, // a key in the link is not enough to act
		{"POST", "/api/stop", a.key, "evil.example", "", 403},
		{"POST", "/api/stop", a.key, "", "http://evil.example", 403},
		{"POST", "/api/trash", a.key, "", "", 400},
		{"GET", "/api/thumb?i=1&scan=1", "", "", "", 403},
		{"POST", "/api/open", a.key, "", "", 403}, // needs the ticket
	} {
		if got := try(x.m, x.p, x.k, x.h, x.o); got != x.want {
			t.Errorf("%s %s host=%q origin=%q: %d, want %d", x.m, x.p, x.h, x.o, got, x.want)
		}
	}
	a.link()
	for i, want := range []int{200, 403} { // the start link works once
		r, _ := http.NewRequest("POST", "http://"+a.host+"/api/open", nil)
		r.Header.Set("X-Ticket", a.ticket)
		res, err := http.DefaultTransport.RoundTrip(r)
		if err != nil || res.StatusCode != want {
			t.Errorf("ticket use %d: %v %v", i+1, res.StatusCode, err)
		}
	}
}
