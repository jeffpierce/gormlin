//go:build ceftrustedinput && windows

package cef

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

// CEF re-executes this test binary as its renderer/GPU subprocesses, so the
// engine must be bootstrapped before anything else, as cmd/gormlin does.
func TestMain(m *testing.M) {
	dir := os.Getenv("GORMLIN_CEF_RELEASE_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "GORMLIN_CEF_RELEASE_DIR must name the CEF runtime directory (the dist/cef folder)")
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
	if os.Getenv(trustedInputProbeRootEnv) != "" {
		os.Exit(m.Run())
	}
	os.Exit(runTrustedInputProbeChild())
}

// CEF can retain BrowserMetrics and cef.log after Host.Shutdown on Windows.
// Give the test process ownership of the profile and remove it from its
// supervisor after that process exits, allowing time for CEF descendants.
func runTrustedInputProbeChild() int {
	root, err := os.MkdirTemp("", "gormlin-cef-trusted-input-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create CEF probe directory: %v\n", err)
		return 1
	}
	cmd := exec.Command(os.Args[0], os.Args[1:]...)
	cmd.Env = append(os.Environ(), trustedInputProbeRootEnv+"="+root)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			code = exited.ExitCode()
		} else {
			fmt.Fprintf(os.Stderr, "run CEF probe child: %v\n", err)
			code = 1
		}
	}
	started := time.Now()
	deadline := started.Add(5 * time.Second)
	for {
		err := os.RemoveAll(root)
		if err == nil {
			fmt.Printf("CEF probe directory removed after probe exit (cleanup=%s)\n", time.Since(started).Round(time.Millisecond))
			return code
		}
		if time.Now().After(deadline) {
			fmt.Fprintf(os.Stderr, "remove CEF probe directory after probe exit: %v\n", err)
			return 1
		}
		time.Sleep(50 * time.Millisecond)
	}
}
