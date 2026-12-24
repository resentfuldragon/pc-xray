//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

var (
	moduser32 = windows.NewLazySystemDLL("user32.dll")
	moddwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	modgdi32  = windows.NewLazySystemDLL("gdi32.dll")
)

// Microsoft's own loader for the web view that comes with Windows.
//
//go:embed loader/WebView2Loader.dll
var loaderDLL []byte

// loadLoader puts the loader on disk and loads it from there. The window library
// then finds it by name; without this it would fall back to loading a copy from
// memory, which is fragile and looks suspicious to virus scanners.
func loadLoader(dir string) error {
	p := filepath.Join(dir, "WebView2Loader.dll")
	if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, loaderDLL) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, loaderDLL, 0o644); err != nil {
			return err
		}
	}
	_, err := windows.LoadLibraryEx(p, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32|windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR)
	return err
}

func windowEnv() []string {
	return append(os.Environ(), "WEBVIEW2_DEFAULT_BACKGROUND_COLOR=FF0B1116")
}

// letForward lets the window process bring its window to the front.
func letForward(pid int) {
	moduser32.NewProc("AllowSetForegroundWindow").Call(uintptr(pid))
}

func showPicker() int { return 1 }

func windowMain(url string) int {
	runtime.LockOSThread()
	data := filepath.Join(os.Getenv("LOCALAPPDATA"), "PC X-Ray")
	os.MkdirAll(data, 0o755)
	// One short log per run, so a window that will not open can be looked into.
	if f, err := os.Create(filepath.Join(data, "log.txt")); err == nil {
		log.SetOutput(f)
	}
	if err := loadLoader(data); err != nil {
		log.Print("loader: ", err)
		return 3
	}
	v, err := webviewloader.GetInstalledVersion()
	log.Printf("web view %q %v", v, err)
	if err != nil || v == "" {
		return 3
	}
	w, h := windowSize(1280, 840)
	win := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:  data,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: "PC X-Ray", Width: w, Height: h, IconId: 1, Center: true,
		},
	})
	if win == nil {
		return 3
	}
	hwnd := uintptr(win.Window())
	fmt.Println("window", hwnd) // tells the engine, so its dialogs open on top
	darkFrame(hwnd)
	moduser32.NewProc("SetForegroundWindow").Call(hwnd)
	mw, mh := windowSize(860, 560)
	win.SetSize(int(mw), int(mh), webview2.HintMin)
	win.Navigate(url)
	log.Print("window open")
	win.Run()
	return 0
}

// windowSize scales a size for the display and keeps it on the screen.
func windowSize(w, h int) (uint, uint) {
	dpi := uintptr(96)
	if p := moduser32.NewProc("GetDpiForSystem"); p.Find() == nil {
		dpi, _, _ = p.Call()
	}
	m := moduser32.NewProc("GetSystemMetrics")
	sw, _, _ := m.Call(0)
	sh, _, _ := m.Call(1)
	return uint(min(w*int(dpi)/96, int(sw)*94/100)), uint(min(h*int(dpi)/96, int(sh)*88/100))
}

func darkFrame(hwnd uintptr) {
	on := int32(1)
	if p := moddwmapi.NewProc("DwmSetWindowAttribute"); p.Find() == nil {
		p.Call(hwnd, 20, uintptr(unsafe.Pointer(&on)), 4)
	}
	if p := moduser32.NewProc("SetClassLongPtrW"); p.Find() == nil {
		brush, _, _ := modgdi32.NewProc("CreateSolidBrush").Call(0x0016110B)
		p.Call(hwnd, ^uintptr(9), brush) // GCLP_HBRBACKGROUND is -10
	}
}

// openBrowser prefers a plain app window from Edge or Chrome over a browser tab.
func openBrowser(url string) error {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		for _, exe := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			if p := filepath.Join(base, exe); base != "" {
				if _, err := os.Stat(p); err == nil && exec.Command(p, "--app="+url).Start() == nil {
					return nil
				}
			}
		}
	}
	u, _ := windows.UTF16PtrFromString(url)
	return windows.ShellExecute(0, nil, u, nil, nil, windows.SW_SHOWNORMAL)
}
