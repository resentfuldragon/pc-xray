package main

import (
	"path/filepath"
	"slices"
	"strings"
)

// guard decides what is off limits. It errs on the side of locking: a locked
// item still shows up in the map, it just cannot be deleted from here.
type guard struct {
	inherit map[string]uint8 // folders locked together with everything in them
	self    map[string]bool  // folders that must stay, though their contents may go
	synced  []string         // cloud-synced folders, for the warning in the review list
	skip    map[string]bool  // never entered: /proc, network mounts and the like
	open    map[string]bool  // the user's own places that sit inside a system folder, like /run/media
	home    string           // on Linux, dotfiles in here are settings
}

func norm(p string) string {
	p = strings.ToLower(filepath.Clean(p))
	if len(p) > 1 {
		p = strings.TrimRight(p, `\/`)
	}
	return p
}

// Folders managed by a launcher or store, matched anywhere.
var libraryNames = map[string]bool{
	"steamapps": true, "windowsapps": true, "xboxgames": true, "wpsystem": true, "epic games": true,
	"riot games": true, "gog galaxy": true, "gog games": true, "ubisoft game launcher": true,
	"battle.net": true, "ea games": true, "origin games": true, "rockstar games": true, "wudownloadcache": true,
}

// Folders where identical files are there on purpose.
var skipAnalyze = map[string]bool{
	"node_modules": true, "site-packages": true, "__pycache__": true, "venv": true, "env": true,
	"bower_components": true, "vendor": true,
}

func volumeRoot(p string) string {
	v := filepath.VolumeName(p)
	return norm(v + string(filepath.Separator))
}

// classify looks at one folder. inherited says whether the lock also covers
// everything inside it.
func (g *guard) classify(path, name string) (lock uint8, inherited, noAnalyze bool) {
	p, n := norm(path), strings.ToLower(name)
	parent := norm(filepath.Dir(path))
	root := volumeRoot(path)
	if l, ok := g.inherit[p]; ok {
		return l, true, true
	}
	if g.self[p] {
		return lockUserDir, false, false
	}
	if g.home != "" && parent == g.home && (strings.HasPrefix(n, ".") || n == "snap") {
		return lockAppData, true, true
	}
	if n == "lost+found" || n == ".trash" || strings.HasPrefix(n, ".trash-") {
		return lockSystem, true, true
	}
	if parent == root && p != root {
		if l, ok := systemAtRoot[n]; ok {
			return l, true, true
		}
		if strings.HasPrefix(n, "found.0") {
			return lockSystem, true, true
		}
		if n == "users" {
			return lockUserDir, false, false
		}
	}
	users := norm(filepath.Join(filepath.VolumeName(path)+string(filepath.Separator), usersFolder))
	if parent == users {
		return lockUserDir, false, false
	}
	if up := norm(filepath.Dir(filepath.Dir(path))); up == users && isCloudRoot(n) {
		return lockUserDir, false, false
	}
	if n == "appdata" && norm(filepath.Dir(filepath.Dir(path))) == users {
		return lockAppData, true, true
	}
	if libraryNames[n] {
		return lockLibrary, true, true
	}
	if skipAnalyze[n] || strings.HasPrefix(n, ".") || strings.HasSuffix(n, ".lrdata") || strings.HasSuffix(n, ".photoslibrary") {
		return lockNone, false, true
	}
	return lockNone, false, false
}

// classifyRoot works out the state for a scan root by looking at the folders
// above it, so scanning C:\Windows\Temp directly is just as locked as reaching it
// from C:\.
func (g *guard) classifyRoot(path string) (inheritLock uint8, noAnalyze bool) {
	p := filepath.Clean(path)
	for {
		if g.open[norm(p)] {
			return
		}
		l, inh, na := g.classify(p, filepath.Base(p))
		if inh && inheritLock == lockNone {
			inheritLock = l
		}
		noAnalyze = noAnalyze || na
		up := filepath.Dir(p)
		if up == p {
			return
		}
		p = up
	}
}

func (g *guard) fileLock(dir string, e entry) uint8 {
	if e.system {
		return lockSystem
	}
	if g.home != "" && strings.HasPrefix(e.name, ".") && norm(dir) == g.home {
		return lockAppData
	}
	if e.odd {
		return lockDenied
	}
	return lockNone
}

func (g *guard) isSynced(path string) bool {
	p := norm(path)
	for _, s := range g.synced {
		if strings.HasPrefix(p, s+string(filepath.Separator)) {
			return true
		}
	}
	return slices.ContainsFunc(strings.FieldsFunc(p, func(r rune) bool { return r == '\\' || r == '/' }), isCloudRoot)
}

// isCloudRoot knows the usual names of synced folders (in lower case).
func isCloudRoot(n string) bool {
	return n == "dropbox" || n == "google drive" || n == "my drive" || n == "iclouddrive" ||
		n == "onedrive" || strings.HasPrefix(n, "onedrive - ")
}
