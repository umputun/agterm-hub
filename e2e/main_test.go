//go:build e2e

// Package e2e drives the page in a headless WebKit over the real server and a stand-in of agterm. README.md says how to
// write a test here.
package e2e

import (
	"flag"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	log "github.com/go-pkgz/lgr"
)

var (
	atOnce  = flag.Int("pages", 14, "tests at once, each with a server and its pages")
	drivers = flag.Int("browsers", 4, "browsers these tests share")
	late    = flag.Duration("late", 0, "the longest random delay of each request and of each answer")
	logged  = flag.Bool("hublog", false, "print the logs of the servers")
)

func TestMain(m *testing.M) {
	flag.Parse()
	out := io.Discard
	if *logged {
		out = os.Stderr
	}
	log.Setup(log.Debug, log.Msec, log.Out(out), log.Err(out))
	// the server has no zone of its own, and one that is not that of its pages can be at another day
	here, err := time.LoadLocation(midday())
	if err != nil {
		fmt.Fprintln(os.Stderr, "find the zone of the tests:", err)
		os.Exit(1)
	}
	time.Local = here
	if err := os.Setenv("TZ", midday()); err != nil { // the hub follows the Mac without it
		fmt.Fprintln(os.Stderr, "set the zone of the tests:", err)
		os.Exit(1)
	}
	pages = newPool(*drivers)
	turns = make(chan struct{}, *atOnce)
	code := m.Run()
	if err := pages.close(); err != nil {
		fmt.Fprintln(os.Stderr, "end the browsers:", err)
	}
	os.Exit(code)
}
