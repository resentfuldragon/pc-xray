//go:build linux

package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
)

// The window is GTK with WebKit, loaded at run time if the system has them.

var gtk struct {
	once sync.Once
	err  error

	initCheck       func(argc, argv uintptr) bool
	windowNew       func(kind int32) uintptr
	setTitle        func(w uintptr, s string)
	setSize         func(w uintptr, x, y int32)
	setMinSize      func(w uintptr, x, y int32)
	setIconName     func(w uintptr, s string)
	add             func(c, w uintptr)
	showAll         func(w uintptr)
	run             func()
	quit            func()
	connect         func(obj uintptr, sig string, cb, data, destroy uintptr, flags int32) uint64
	setPrgname      func(s string)
	chooserNew      func(title string, parent uintptr, action int32, ok, cancel string) uintptr
	dialogRun       func(d uintptr) int32
	chooserFilename func(d uintptr) string
}

func loadGTK() error {
	gtk.once.Do(func() {
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			gtk.err = errors.New("no display")
			return
		}
		h, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			gtk.err = err
			return
		}
		for name, fn := range map[string]any{
			"gtk_init_check": &gtk.initCheck, "gtk_window_new": &gtk.windowNew, "gtk_window_set_title": &gtk.setTitle,
			"gtk_window_set_default_size": &gtk.setSize, "gtk_widget_set_size_request": &gtk.setMinSize,
			"gtk_window_set_icon_name": &gtk.setIconName, "gtk_container_add": &gtk.add, "gtk_widget_show_all": &gtk.showAll,
			"gtk_main": &gtk.run, "gtk_main_quit": &gtk.quit, "g_signal_connect_data": &gtk.connect, "g_set_prgname": &gtk.setPrgname,
			"gtk_file_chooser_native_new": &gtk.chooserNew, "gtk_native_dialog_run": &gtk.dialogRun, "gtk_file_chooser_get_filename": &gtk.chooserFilename,
		} {
			sym, err := purego.Dlsym(h, name)
			if err != nil {
				gtk.err = err
				return
			}
			purego.RegisterFunc(fn, sym)
		}
	})
	return gtk.err
}

var mainWindow atomic.Uintptr // only Windows needs to know it

func letForward(int) {}

func windowEnv() []string {
	env := os.Environ()
	if os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER") == "" {
		env = append(env, "WEBKIT_DISABLE_DMABUF_RENDERER=1") // blank windows on some graphics drivers
	}
	return env
}

func startGTK() bool {
	runtime.LockOSThread()
	if loadGTK() != nil {
		return false
	}
	gtk.setPrgname("pc-xray") // ties the window to the menu entry and its icon
	return gtk.initCheck(0, 0)
}

func showPicker() int {
	if !startGTK() {
		return 3
	}
	const selectFolder, accept = 2, -3
	d := gtk.chooserNew("Choose a folder to X-ray", 0, selectFolder, "Choose", "Cancel")
	if gtk.dialogRun(d) != accept {
		return 1
	}
	fmt.Println(gtk.chooserFilename(d))
	return 0
}

var webkits = []string{"libwebkit2gtk-4.1.so.0", "libwebkit2gtk-4.0.so.37"}

func windowMain(url string) int {
	if !startGTK() {
		return 3
	}
	var h uintptr
	var err error
	for _, lib := range webkits {
		if h, err = purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			break
		}
	}
	if err != nil {
		return 3
	}
	var viewNew func() uintptr
	var loadURI func(v uintptr, s string)
	var background func(v uintptr, rgba *[4]float64)
	purego.RegisterLibFunc(&viewNew, h, "webkit_web_view_new")
	purego.RegisterLibFunc(&loadURI, h, "webkit_web_view_load_uri")
	purego.RegisterLibFunc(&background, h, "webkit_web_view_set_background_color")
	win := gtk.windowNew(0)
	gtk.setTitle(win, "PC X-Ray")
	gtk.setIconName(win, "pc-xray")
	gtk.setSize(win, 1280, 840)
	view := viewNew()
	gtk.setMinSize(view, 860, 560)
	background(view, &[4]float64{0x0B / 255.0, 0x11 / 255.0, 0x16 / 255.0, 1})
	gtk.add(win, view)
	gtk.connect(win, "destroy", purego.NewCallback(func(w, data uintptr) uintptr { gtk.quit(); return 0 }), 0, 0, 0)
	loadURI(view, url)
	gtk.showAll(win)
	gtk.run()
	return 0
}

// openBrowser prefers a plain app window over a browser tab.
func openBrowser(url string) error {
	for _, b := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "microsoft-edge", "vivaldi"} {
		if p, err := exec.LookPath(b); err == nil && start(p, "--app="+url) == nil {
			return nil
		}
	}
	return start("xdg-open", url)
}
