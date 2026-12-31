// PC X-Ray shows what fills a disk, finds duplicate files and blurry photos, and
// moves what you pick to the Recycle Bin or Trash. It never goes online.
package main

import (
	"flag"
	"fmt"
	"os"
)

const version = "1.2.0"

func main() {
	serve := flag.String("serve", "", "only run the engine on this address and print its URL")
	window := flag.Bool("window", false, "internal: show the page given on standard input")
	pick := flag.Bool("pick", false, "internal: show a folder picker and print the choice")
	flag.Parse()
	if *window || *pick {
		os.Exit(helper(*window))
	}
	a := newApp()
	addr := "127.0.0.1:0"
	if *serve != "" {
		addr = *serve
	}
	url, err := a.listen(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not start:", err)
		os.Exit(1)
	}
	if *serve != "" {
		fmt.Println(url)
		select {}
	}
	runWindow(a, url)
	a.settle()
}
