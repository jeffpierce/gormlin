//go:build cefsitewitness

package main

import (
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

const siteWitnessProfileEnv = "GORMLIN_CEF_SITE_WITNESS_PROFILE"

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
	cmd := exec.Command(executable, "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=120s")
	cmd.Env = append(os.Environ(), siteWitnessProfileEnv+"="+t.TempDir())
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
	return "", true
}
