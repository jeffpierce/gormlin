package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

const cefChildExitEnv = "GORMLIN_TEST_CEF_CHILD_EXIT"

// Captured from the 2026-12-07 macOS witness (dist 0.1.1760+d4ba2e04, a
// helper run by hand with GORMLIN_CEF_DIR=/nonexistent): the child wrote
// CEF_SANDBOX|child|outcome=refused|cause=child_bootstrap_failed|
// stage=engine_preflight to stderr and its --log-file, and exited 70 instead
// of starting the app.
func TestExitFailedCEFChildWritesReceiptAndExits(t *testing.T) {
	if os.Getenv(cefChildExitEnv) == "1" {
		os.Exit(*exitFailedCEFChild("engine_preflight", errors.New("stat /nonexistent/framework: no such file\nsecond line")))
		t.Fatal("exitFailedCEFChild returned")
	}
	logPath := filepath.Join(t.TempDir(), "cef.log")
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitFailedCEFChildWritesReceiptAndExits$",
		"--", "--type=renderer", "--log-file="+logPath)
	cmd.Env = append(os.Environ(), cefChildExitEnv+"=1")
	stderr, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != cef.HelperExitBootstrapFailed {
		t.Fatalf("child exit = %v, want status %d; output:\n%s", err, cef.HelperExitBootstrapFailed, stderr)
	}
	want := "CEF_SANDBOX|child|outcome=refused|cause=child_bootstrap_failed|stage=engine_preflight|pid="
	if !strings.Contains(string(stderr), want) {
		t.Fatalf("stderr lacks the receipt %q:\n%s", want, stderr)
	}
	logged, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatalf("receipt never reached --log-file: %v", readErr)
	}
	line := string(logged)
	if !strings.HasPrefix(line, want) || strings.Count(line, "\n") != 1 ||
		!strings.Contains(line, "error=stat /nonexistent/framework: no such file second line") {
		t.Fatalf("--log-file receipt is not one clean line: %q", line)
	}
}

func TestCEFChildSwitches(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		child bool
	}{
		{[]string{"--type=renderer", "--seatbelt-client=42"}, true},
		{[]string{"--type=gpu-process"}, true},
		{[]string{"--type="}, false},
		{[]string{"--no-window"}, false},
		{nil, false},
	} {
		if got := hasCEFTypeSwitch(tc.args); got != tc.child {
			t.Errorf("hasCEFTypeSwitch(%q) = %v, want %v", tc.args, got, tc.child)
		}
	}
	if got := cefChildLogFile([]string{"--type=renderer", "--log-file=/Users/x/.gormlin/logs/cef.log"}); got != "/Users/x/.gormlin/logs/cef.log" {
		t.Errorf("cefChildLogFile = %q", got)
	}
	if got := cefChildLogFile([]string{"--type=renderer"}); got != "" {
		t.Errorf("cefChildLogFile without the switch = %q, want empty", got)
	}
}

func TestCEFChildReturnCodes(t *testing.T) {
	for _, tc := range []struct {
		err   error
		want  int
		cause string
	}{
		{errors.New("could not resolve engine"), cef.HelperExitBootstrapFailed, "child_bootstrap_failed"},
		{errors.Join(cef.ErrEngineMissing, cef.ErrSandboxHandoffRefused), cef.HelperExitSandboxRefused, "child_sandbox_refused"},
	} {
		if code, cause := cefChildFailure(tc.err); code != tc.want || cause != tc.cause {
			t.Fatalf("cefChildFailure(%v) = %d, %q; want %d, %q", tc.err, code, cause, tc.want, tc.cause)
		}
	}
}
