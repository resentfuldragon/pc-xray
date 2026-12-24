package main

import (
	"os"
	"testing"
	"time"
)

// The app opens its window by starting itself again, so the test program has to
// answer to the same call.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "-window" {
		os.Exit(helper(true))
	}
	os.Exit(m.Run())
}

// TestWindowShowsThePage opens the real window and waits for the page in it to
// load and connect.
func TestWindowShowsThePage(t *testing.T) {
	if why := noWindowHere(); why != "" {
		t.Skip(why)
	}
	a := newApp()
	url, err := a.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan bool, 1)
	go func() { ended <- showWindow(a, url) }()
	for start := time.Now(); a.open.Load() == 0; time.Sleep(50 * time.Millisecond) {
		select {
		case <-ended:
			t.Fatal("the window closed before the page loaded")
		default:
		}
		if time.Since(start) > windowPatience+5*time.Second {
			t.Fatal("the page never loaded")
		}
	}
	closeWindowForTest()
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the app kept running after its window closed")
	}
}
