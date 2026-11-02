//go:build ceftrustedinput && windows

package cef

import (
	"fmt"
	"os"
	"testing"
)

// CEF re-executes this test binary as its renderer/GPU subprocesses, so the
// engine must be bootstrapped before anything else, as cmd/gormlin does.
func TestMain(m *testing.M) {
	dir := os.Getenv("GORMLIN_CEF_RELEASE_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "GORMLIN_CEF_RELEASE_DIR must name the CEF runtime directory (the dist/cef folder)")
		os.Exit(2)
	}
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
