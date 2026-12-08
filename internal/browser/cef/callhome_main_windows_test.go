//go:build cefcallhome && windows

package cef

import (
	"flag"
	"fmt"
	"os"
	"testing"
)

// The measurement test passes Chromium switches such as --log-net-log=FILE on
// its own command line. Declaring them as Go flags lets flag.Parse accept them
// while CEF reads the same command line for its browser-process switches.
func init() {
	flag.String("log-net-log", "", "Chromium NetLog output file (read by CEF)")
	flag.String("host-resolver-rules", "", "Chromium host mapping (read by CEF)")
	flag.String("net-log-capture-mode", "", "Chromium NetLog capture mode (read by CEF)")
}

// CEF re-executes this test binary as its subprocesses, so bootstrap first.
func TestMain(m *testing.M) {
	dir := os.Getenv("GORMLIN_CEF_RELEASE_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "GORMLIN_CEF_RELEASE_DIR must name the CEF runtime directory")
		os.Exit(2)
	}
	AllowStandaloneWindowsWitness()
	rc, err := Bootstrap(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap CEF: %v\n", err)
		os.Exit(2)
	}
	if rc >= 0 {
		os.Exit(rc)
	}
	os.Exit(m.Run())
}
