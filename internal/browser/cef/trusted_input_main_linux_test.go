//go:build ceftrustedinput && linux

package cef

import (
	"fmt"
	"os"
	"testing"
)

// As the Windows twin, plus Linux's locked main-thread loop that owns CEF Views.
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
	code := 0
	if err := RunMainThread(func() error { code = m.Run(); return nil }); err != nil {
		fmt.Fprintf(os.Stderr, "main-thread loop: %v\n", err)
		os.Exit(2)
	}
	os.Exit(code)
}
