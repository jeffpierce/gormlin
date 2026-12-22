//go:build cefsitewitness

package main

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

const siteWitnessProfileEnv = "GORMLIN_CEF_SITE_WITNESS_PROFILE"

// siteWitnessSwitches are more of CEF's switches, set before the witness starts.
var siteWitnessSwitches []string

func siteWitnessWith(_ *testing.T, switches ...string) { siteWitnessSwitches = switches }

// GORMLIN_CEF_RELEASE_DIR names the cef folder tools\build.ps1 stages. Each
// witness runs in a child process, which is also its own CEF subprocess image.
func init() {
	if os.Getenv(siteWitnessProfileEnv) == "" {
		return
	}
	cef.AllowStandaloneWindowsWitness()
	code, err := cef.Bootstrap(os.Getenv("GORMLIN_CEF_RELEASE_DIR"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap site witness:", err)
		os.Exit(2)
	}
	if code >= 0 {
		os.Exit(code)
	}
}

var user32 = windows.NewLazySystemDLL("user32.dll")

// hideSiteWitnessWindows moves this process's windows off the desktop, which
// someone may be using. They stay shown, so pages behave as in a real window.
func hideSiteWitnessWindows() {
	_ = windows.EnumWindows(windows.NewCallback(func(window windows.HWND, _ uintptr) uintptr {
		var process uint32
		if _, err := windows.GetWindowThreadProcessId(window, &process); err == nil && process == windows.GetCurrentProcessId() {
			const noSizeZOrderActivate = 0x1 | 0x4 | 0x10
			_, _, _ = user32.NewProc("SetWindowPos").Call(uintptr(window), 0, uintptr(20000), uintptr(20000), 0, 0, noSizeZOrderActivate)
		}
		return 1
	}), nil)
}

// siteWitnessRoot is the profile folder of the running witness. In the parent
// it runs the child instead; the caller then returns.
func siteWitnessRoot(t *testing.T) (root string, supervised bool) {
	t.Helper()
	if root := os.Getenv(siteWitnessProfileEnv); root != "" {
		return root, false
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, append([]string{"-test.run=^" + t.Name() + "$", "-test.v", "-test.timeout=120s",
		"witness", "--ignore-certificate-errors"}, siteWitnessSwitches...)...) // CEF reads its switches from here: the TLS fixture signs for itself
	cmd.Env = append(os.Environ(), siteWitnessProfileEnv+"="+t.TempDir())
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
	return "", true
}
