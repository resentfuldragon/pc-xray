package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed ui
var uiFiles embed.FS

// app is the whole program state. The window talks to it over a loopback port
// that only accepts requests carrying the key made up at startup.
type app struct {
	key    string // needed on every request
	ticket string // in the start link, traded once for the key, since other users can see command lines
	used   atomic.Bool
	tmu    sync.Mutex // guards ticket
	host   string
	mu     sync.Mutex
	sc     *scan
	open   atomic.Int32 // pages connected
	seen   atomic.Bool
}

type obj = map[string]any

func secret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func newApp() *app {
	return &app{key: secret()}
}

func (a *app) listen(addr string) (string, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	a.host = l.Addr().String()
	go (&http.Server{Handler: a.handler(), ReadHeaderTimeout: 10 * time.Second}).Serve(l)
	return a.link(), nil
}

// link makes a fresh start link; any earlier one stops working.
func (a *app) link() string {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	a.ticket = secret()
	a.used.Store(false)
	return "http://" + a.host + "/?t=" + a.ticket
}

// trade checks a ticket and uses it up.
func (a *app) trade(t string) bool {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	return same(t, a.ticket) && a.used.CompareAndSwap(false, true)
}

func (a *app) handler() http.Handler {
	ui, _ := fs.Sub(uiFiles, "ui")
	files := http.FileServerFS(ui)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})
	api := func(pattern string, h func(r *http.Request) (any, int)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !a.allowed(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			v, code := h(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(v)
		})
	}
	// withScan runs h with the finished tree locked for reading or writing.
	withScan := func(write bool, h func(sc *scan, r *http.Request) (any, int)) func(r *http.Request) (any, int) {
		return func(r *http.Request) (any, int) {
			sc := a.current()
			if sc == nil || !sc.ready.Load() {
				return obj{"error": "no scan"}, 409
			}
			if write {
				sc.s.mu.Lock()
				defer sc.s.mu.Unlock()
			} else {
				sc.s.mu.RLock()
				defer sc.s.mu.RUnlock()
			}
			return h(sc, r)
		}
	}

	mux.HandleFunc("POST /api/open", func(w http.ResponseWriter, r *http.Request) {
		if !a.local(r) || !a.trade(r.Header.Get("X-Ticket")) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(obj{"key": a.key})
	})
	api("GET /api/start", func(r *http.Request) (any, int) {
		return obj{"disks": listDisks(), "places": listPlaces(), "os": runtime.GOOS, "version": version,
			"picker": hasPicker(), "sep": string(filepath.Separator)}, 200
	})
	api("GET /api/status", func(r *http.Request) (any, int) { return a.status(), 200 })
	api("POST /api/pick", func(r *http.Request) (any, int) {
		p, err := pickFolder()
		if err != nil {
			return obj{"error": "Couldn't open a folder picker"}, 200
		}
		return obj{"path": p}, 200
	})
	api("POST /api/scan", func(r *http.Request) (any, int) {
		var q struct {
			Roots  []string
			MinDup int64
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil {
			return obj{"error": "bad request"}, 400
		}
		roots, bad := cleanRoots(q.Roots)
		if bad != "" {
			return obj{"error": "Can't open " + bad}, 200
		}
		if len(roots) == 0 {
			return obj{"error": "Pick a disk or folder first"}, 200
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.sc != nil {
			a.sc.trash.mu.Lock()
			busy := a.sc.trash.Running
			a.sc.trash.mu.Unlock()
			if busy {
				return obj{"error": "Files are still being moved"}, 200
			}
			a.sc.cancel()
		}
		a.sc = startScan(newGuard(), roots, max(1, q.MinDup))
		return obj{"id": a.sc.id}, 200
	})
	api("POST /api/stop", func(r *http.Request) (any, int) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.sc != nil {
			a.sc.cancel()
			if !a.sc.ready.Load() {
				a.sc = nil
			}
		}
		return obj{}, 200
	})
	api("GET /api/dir", withScan(false, a.dirView))
	api("GET /api/top", withScan(false, func(sc *scan, r *http.Request) (any, int) {
		id, ok := sc.nodeID(r.FormValue("id"))
		if !ok || !sc.s.isDir(id) {
			return obj{"error": "gone"}, 404
		}
		kind, err := strconv.Atoi(r.FormValue("kind"))
		if err != nil {
			kind = -1
		}
		items := []obj{}
		for _, f := range biggest(sc.s, id, kind, 200) {
			items = append(items, sc.fileView(f))
		}
		return obj{"items": items}, 200
	}))
	api("GET /api/dups", withScan(false, a.dupView))
	api("GET /api/blur", withScan(false, a.blurView))
	api("GET /api/review", withScan(false, a.reviewView))
	api("POST /api/mark", withScan(true, func(sc *scan, r *http.Request) (any, int) {
		var q struct {
			Ids []int32
			On  bool
			Src string
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || sc.busy() {
			return obj{"error": "bad request"}, 400
		}
		if q.Src != fromDups && q.Src != fromBlur {
			q.Src = fromSpace
		}
		refused := []obj{}
		for _, id := range q.Ids {
			if why := sc.mark(id, q.On, q.Src); why != "" {
				refused = append(refused, obj{"i": id, "why": why})
			}
		}
		return obj{"refused": refused, "marks": sc.markTotals()}, 200
	}))
	api("POST /api/clear", withScan(true, func(sc *scan, r *http.Request) (any, int) {
		if sc.busy() {
			return obj{"error": "busy"}, 400
		}
		clear(sc.marks)
		return obj{"marks": sc.markTotals()}, 200
	}))
	api("POST /api/dups/pick", withScan(true, func(sc *scan, r *http.Request) (any, int) {
		var q struct {
			Rule string
			Kind int
		}
		q.Kind = -1
		if json.NewDecoder(r.Body).Decode(&q) != nil || sc.busy() {
			return obj{"error": "bad request"}, 400
		}
		sc.pickDuplicates(q.Rule, q.Kind)
		return obj{"marks": sc.markTotals()}, 200
	}))
	api("POST /api/trash", func(r *http.Request) (any, int) {
		// The page sends the totals it showed. If they no longer match, the list
		// changed under it and nothing is moved.
		var q struct {
			Count int
			Size  int64
		}
		sc := a.current()
		if sc == nil || !sc.ready.Load() || json.NewDecoder(r.Body).Decode(&q) != nil {
			return obj{"error": "bad request"}, 400
		}
		sc.s.mu.RLock()
		t := sc.markTotals()
		sc.s.mu.RUnlock()
		if t["count"] != q.Count || t["size"] != q.Size || q.Count == 0 {
			return obj{"error": "The list changed. Look it over once more."}, 200
		}
		if !sc.runTrash() {
			return obj{"error": "Already moving files"}, 200
		}
		return obj{}, 200
	})
	api("POST /api/reveal", func(r *http.Request) (any, int) {
		var q struct{ Id int32 }
		sc := a.current()
		if sc == nil || !sc.ready.Load() || json.NewDecoder(r.Body).Decode(&q) != nil {
			return obj{"error": "bad request"}, 400
		}
		sc.s.mu.RLock()
		ok := q.Id > 0 && int(q.Id) < len(sc.s.nodes)
		p := ""
		if ok {
			p = sc.s.path(q.Id)
		}
		sc.s.mu.RUnlock()
		if !ok {
			return obj{"error": "gone"}, 404
		}
		if err := reveal(p); err != nil {
			return obj{"error": "Couldn't open the file manager"}, 200
		}
		return obj{}, 200
	})
	api("POST /api/openbin", func(r *http.Request) (any, int) {
		if err := openBin(); err != nil {
			return obj{"error": "Couldn't open it"}, 200
		}
		return obj{}, 200
	})
	mux.HandleFunc("GET /api/thumb", func(w http.ResponseWriter, r *http.Request) {
		sc := a.current()
		if !a.allowed(r) || sc == nil || !sc.ready.Load() {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		id, ok := sc.nodeID(r.FormValue("i"))
		if !ok || r.FormValue("scan") != strconv.FormatInt(sc.id, 10) {
			http.NotFound(w, r)
			return
		}
		long := thumbSmall
		if r.FormValue("big") != "" {
			long = thumbLarge
		}
		b, err := sc.thumb(r.Context(), id, long)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Write(b)
	})
	// Held open for as long as the page is; browser mode quits when it closes.
	mux.HandleFunc("GET /api/alive", func(w http.ResponseWriter, r *http.Request) {
		if !a.allowed(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		a.open.Add(1)
		a.seen.Store(true)
		defer a.open.Add(-1)
		f, _ := w.(http.Flusher)
		for {
			if _, err := w.Write([]byte(".")); err != nil {
				return
			}
			if f != nil {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	})
	return mux
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// local turns away other web pages that try to reach the app through the browser.
func (a *app) local(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return r.Host == a.host && (o == "" || o == "http://"+a.host)
}

func (a *app) allowed(r *http.Request) bool {
	if !a.local(r) {
		return false
	}
	k := r.Header.Get("X-Key")
	if k == "" && r.Method == http.MethodGet {
		k = r.URL.Query().Get("k")
	}
	return same(k, a.key)
}

func (a *app) current() *scan {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sc
}

// settle waits for files that are still being moved, so closing the window never
// cuts a move in half.
func (a *app) settle() {
	for sc := a.current(); sc != nil && sc.busy(); {
		time.Sleep(50 * time.Millisecond)
	}
}

func (sc *scan) busy() bool {
	sc.trash.mu.Lock()
	defer sc.trash.mu.Unlock()
	return sc.trash.Running
}

func (sc *scan) nodeID(v string) (int32, bool) {
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n < 0 || int(n) >= len(sc.s.nodes) {
		return 0, false
	}
	return int32(n), true
}

// cleanRoots checks the requested folders and drops any inside another.
func cleanRoots(in []string) (out []string, bad string) {
	for _, p := range in {
		p = strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"`))
		if p == "" {
			continue
		}
		if len(p) == 2 && p[1] == ':' {
			p += `\`
		}
		if p == "~" || strings.HasPrefix(p, "~/") {
			if h, err := os.UserHomeDir(); err == nil {
				p = h + p[1:]
			}
		}
		full, err := filepath.Abs(p)
		if err != nil {
			return nil, p
		}
		full = realPath(full)
		if fi, err := os.Stat(full); err != nil || !fi.IsDir() {
			return nil, p
		}
		out = append(out, full)
	}
	var keep []string
	for i, p := range out {
		inside := false
		for j, o := range out {
			a, b := foldPath(p), foldPath(o)
			if i != j && (strings.HasPrefix(a, strings.TrimRight(b, `\/`)+string(filepath.Separator)) || (a == b && j < i)) {
				inside = true
			}
		}
		if !inside {
			keep = append(keep, p)
		}
	}
	return keep, ""
}

func (sc *scan) markTotals() obj {
	n, size := 0, int64(0)
	for _, id := range sc.picked() {
		n++
		size += sc.s.nodes[id].size
	}
	return obj{"count": n, "size": size}
}

func (a *app) status() any {
	sc := a.current()
	if sc == nil {
		return obj{"scan": nil}
	}
	v := obj{"id": sc.id, "roots": sc.roots, "ready": sc.ready.Load(), "files": sc.walk.files.Load(),
		"folders": sc.walk.folders.Load(), "bytes": sc.walk.bytes.Load(), "denied": sc.walk.denied.Load(),
		"current": sc.walk.current.Load(), "ms": time.Since(sc.started).Milliseconds()}
	if !sc.ready.Load() {
		return obj{"scan": v}
	}
	v["ms"] = sc.wdone.Load()
	prog := func(p *progress) obj {
		return obj{"state": p.state.Load(), "done": p.done.Load(), "total": p.total.Load()}
	}
	dups, blur := prog(&sc.dupPr), prog(&sc.blurPr)
	sc.s.mu.RLock()
	groups, extra, waste := 0, 0, int64(0)
	for i := range sc.groups {
		if n := len(sc.live(&sc.groups[i])); n > 1 {
			groups++
			extra += n - 1
			waste += int64(n-1) * sc.groups[i].size
		}
	}
	dups["groups"], dups["extra"], dups["waste"] = groups, extra, waste
	lv := [3]int{}
	for _, h := range sc.hits {
		if sc.s.nodes[h.id].flags&fGone == 0 {
			lv[blurLevel(float64(h.score))-1]++
		}
	}
	blur["levels"] = lv
	v["marks"] = sc.markTotals()
	v["size"] = sc.s.nodes[0].size
	sc.s.mu.RUnlock()
	v["dups"], v["blur"] = dups, blur
	sc.trash.mu.Lock()
	b, _ := json.Marshal(&sc.trash)
	sc.trash.mu.Unlock()
	v["trash"] = json.RawMessage(b)
	return obj{"scan": v}
}

func (sc *scan) fileView(id int32) obj {
	n := &sc.s.nodes[id]
	v := obj{"i": id, "n": n.name, "s": n.size, "m": n.mod / 1e6, "k": n.kind, "p": sc.s.path(n.parent)}
	if n.flags&fDir != 0 {
		v["d"], v["f"] = true, sc.s.dir(id).files
	}
	if l := sc.s.lockOf(id); l != lockNone {
		v["l"] = lockNames[l]
	}
	if _, ok := sc.marks[id]; ok {
		v["x"] = 1
	} else if sc.covered(n.parent) {
		v["x"] = 2 // goes with its folder
	}
	if canView(n.name) && n.flags&(fDir|fCloud) == 0 {
		v["v"] = true
	}
	return v
}

func (a *app) dirView(sc *scan, r *http.Request) (any, int) {
	s := sc.s
	id, ok := sc.nodeID(r.FormValue("id"))
	if !ok {
		return obj{"error": "gone"}, 404
	}
	if id == 0 && len(sc.roots) == 1 {
		id = 1
	}
	for !s.isDir(id) || s.nodes[id].flags&fGone != 0 {
		id = s.nodes[id].parent
	}
	const maxItems, maxInner = 300, 60
	view := func(c int32) obj {
		v := sc.fileView(c)
		delete(v, "p")
		if s.isDir(c) {
			v["ks"] = s.dir(c).kinds
		}
		return v
	}
	items := []obj{}
	kids := s.children(id)
	total := s.nodes[id].size
	restN, restS := 0, int64(0)
	for i, c := range kids {
		if i >= maxItems {
			restN++
			restS += s.nodes[c].size
			continue
		}
		v := view(c)
		// Second level for the map, only where it would be big enough to see.
		if s.isDir(c) && total > 0 && s.nodes[c].size*400 > total {
			in := []obj{}
			for k, cc := range s.children(c) {
				if k >= maxInner || s.nodes[cc].size*6000 < total {
					break
				}
				in = append(in, view(cc))
			}
			v["c"] = in
		}
		items = append(items, v)
	}
	trail := []obj{}
	for p := id; ; p = s.nodes[p].parent {
		name := s.nodes[p].name
		if p == 0 {
			if len(sc.roots) == 1 {
				break
			}
			name = "Everything scanned"
		}
		trail = append([]obj{{"i": p, "n": name}}, trail...)
		if p == 0 {
			break
		}
	}
	out := obj{"id": id, "path": s.path(id), "size": total, "files": s.dir(id).files, "kinds": s.dir(id).kinds,
		"items": items, "restCount": restN, "restSize": restS, "trail": trail, "self": view(id)}
	if s.nodes[id].parent == 0 && id > 0 {
		for _, d := range listDisks() {
			if norm(d.Path) == norm(s.nodes[id].name) {
				out["disk"] = d
			}
		}
	}
	return out, 200
}

func page(r *http.Request, def int) (from, n int) {
	from, _ = strconv.Atoi(r.FormValue("from"))
	n, _ = strconv.Atoi(r.FormValue("n"))
	if n <= 0 || n > 500 {
		n = def
	}
	return max(0, from), n
}

func (a *app) dupView(sc *scan, r *http.Request) (any, int) {
	from, limit := page(r, 40)
	kind, err := strconv.Atoi(r.FormValue("kind"))
	if err != nil {
		kind = -1
	}
	groups := []obj{}
	kinds := [numKinds]int{}
	total, more := 0, false
	for gi := range sc.groups {
		g := &sc.groups[gi]
		ids := sc.live(g)
		if len(ids) < 2 {
			continue
		}
		k := sc.s.nodes[ids[0]].kind
		kinds[k]++
		if kind >= 0 && int(k) != kind {
			continue
		}
		total++
		if total <= from {
			continue
		}
		if len(groups) >= limit {
			more = true
			continue
		}
		files := []obj{}
		for _, id := range ids {
			files = append(files, sc.fileView(id))
		}
		groups = append(groups, obj{"g": gi, "s": g.size, "files": files})
	}
	return obj{"groups": groups, "total": total, "more": more, "kinds": kinds}, 200
}

func (a *app) blurView(sc *scan, r *http.Request) (any, int) {
	from, limit := page(r, 90)
	level, _ := strconv.Atoi(r.FormValue("level"))
	items := []obj{}
	seen, more := 0, false
	for _, h := range sc.hits {
		lv := blurLevel(float64(h.score))
		if sc.s.nodes[h.id].flags&fGone != 0 || lv > level {
			continue
		}
		seen++
		if seen <= from {
			continue
		}
		if len(items) >= limit {
			more = true
			break
		}
		v := sc.fileView(h.id)
		v["lv"] = lv
		items = append(items, v)
	}
	return obj{"items": items, "more": more}, 200
}

func (a *app) reviewView(sc *scan, r *http.Request) (any, int) {
	from, limit := page(r, 200)
	ids := sc.picked()
	items := []obj{}
	warnSync := 0
	for i, id := range ids {
		last := false
		if gi, ok := sc.groupOf[id]; ok && len(sc.unmarkedCopies(gi)) == 0 {
			last = true
		}
		synced := sc.g.isSynced(sc.s.path(id))
		if synced {
			warnSync++
		}
		if i < from || len(items) >= limit {
			continue
		}
		v := sc.fileView(id)
		v["src"], v["last"], v["sync"] = sc.marks[id], last, synced
		items = append(items, v)
	}
	return obj{"items": items, "marks": sc.markTotals(), "more": len(ids) > from+len(items), "last": sc.allMarked(), "sync": warnSync}, 200
}
