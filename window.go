package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const windowPatience = 25 * time.Second

// The window runs as a second process of the same program. If the system's web view
// crashes or hangs, the engine carries on and the page opens in a browser instead.

func runWindow(a *app, url string) {
	if showWindow(a, url) {
		return
	}
	runBrowser(a, a.link())
}

// showWindow reports whether the window worked and was closed normally.
func showWindow(a *app, url string) bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	c := exec.Command(self, "-window")
	c.Env = windowEnv()
	c.Stdin = strings.NewReader(url + "\n") // not an argument: those are visible to other users
	out, err := c.StdoutPipe()
	if err != nil || c.Start() != nil {
		return false
	}
	letForward(c.Process.Pid)
	ended := make(chan error, 1)
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			var id uintptr
			if n, _ := fmt.Sscanf(sc.Text(), "window %d", &id); n == 1 {
				mainWindow.Store(id)
			}
		}
		ended <- c.Wait()
	}()
	select {
	case err = <-ended:
		return err == nil
	case <-time.After(windowPatience):
	}
	if !a.used.Load() { // the page never loaded
		c.Process.Kill()
		<-ended
		mainWindow.Store(0)
		return false
	}
	return <-ended == nil
}

// helper is that second process, or the folder picker on Linux.
func helper(window bool) int {
	if !window {
		return showPicker()
	}
	url, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return 2
	}
	return windowMain(strings.TrimSpace(url))
}

// runBrowser shows the page in a browser and returns once it has been closed.
func runBrowser(a *app, url string) {
	if err := openBrowser(url); err != nil {
		fmt.Fprintln(os.Stderr, "Open this address in a browser:", url)
	}
	start := time.Now()
	for idle := 0; idle < 8; {
		time.Sleep(time.Second)
		if !a.seen.Load() && time.Since(start) > 10*time.Minute {
			return // no browser ever opened the page
		}
		if a.seen.Load() && a.open.Load() == 0 {
			idle++ // a reload reconnects within a moment
		} else {
			idle = 0
		}
	}
}
