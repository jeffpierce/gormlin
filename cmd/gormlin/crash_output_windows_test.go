package main

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
)

const crashChildEnv = "GORMLIN_CRASH_CHILD_LOGS"

// A native call into address 0 raises 0xc0000005 outside Go code; the runtime
// prints that trace with print(), which SetCrashOutput does not copy.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		if handled, code := computerUseWorkerMain(os.Args[1:], os.Stdout, os.Stderr); handled {
			os.Exit(code)
		}
		if handled, code := capture.WorkerMain(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); handled {
			os.Exit(code)
		}
	}
	if dir := os.Getenv(crashChildEnv); dir != "" {
		armCrashOutput(slog.New(slog.DiscardHandler), dir, "childsession", true)
		_, _, _ = syscall.SyscallN(0)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestWindowsExceptionTraceLandsInCrashFile(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), crashChildEnv+"="+dir)
	if err := cmd.Run(); err == nil {
		t.Fatal("child did not crash")
	}
	data, err := os.ReadFile(filepath.Join(dir, crashOutputName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "Exception 0xc0000005") || !strings.Contains(text, "goroutine 1") {
		t.Fatalf("exception trace missing from crash file:\n%s", text)
	}
	summary := summarizeCrashOutput(text)
	if !summary.crashed || summary.kind != "signal" || !strings.Contains(summary.head, "Exception 0xc0000005") {
		t.Fatalf("summary = %+v", summary)
	}
	reported, kept := harvestCrashOutput(slog.New(slog.DiscardHandler), dir, filepath.Join(dir, crashOutputName))
	if !reported || !kept {
		t.Fatalf("harvest reported=%v kept=%v", reported, kept)
	}
}
