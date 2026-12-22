//go:build cefsitewitness

package main

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Run one cefsitewitness test per process under Xvfb, with
// GORMLIN_CEF_RELEASE_DIR naming the pinned Linux CEF runtime folder and
// "witness --ignore-certificate-errors" after the test flags. Its CEF
// children re-exec this binary.
func TestMain(m *testing.M) {
	runtime.LockOSThread()
	code, err := cef.Bootstrap(os.Getenv("GORMLIN_CEF_RELEASE_DIR"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if code >= 0 {
		os.Exit(code)
	}
	if err := cef.RunMainThread(func() error { code = m.Run(); return nil }); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

// siteWitnessWith names switches the command line has to carry as well.
func siteWitnessWith(t *testing.T, switches ...string) {
	for _, s := range switches {
		if !slices.Contains(os.Args, s) {
			t.Skipf("run it with %s", s)
		}
	}
}

func hideSiteWitnessWindows() {} // the witness has a display of its own

func siteWitnessRoot(t *testing.T) (root string, supervised bool) { return t.TempDir(), false }
