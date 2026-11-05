//go:build windows

package cef

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

// A CEF helper can exit between the shutdown check's snapshot and its image
// query (0.9.912: "query child pid 18948 image: A device attached to the system
// is not functioning."). This holds a child's process object open across its
// exit and asks the same question, so the cause is the real one Windows returns.
func TestProcessImageIdentityChildExitedWhileOpen(t *testing.T) {
	if os.Getenv("GORMLIN_PROCCHECK_HELPER") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(7)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessImageIdentityChildExitedWhileOpen$")
	cmd.Env = append(os.Environ(), "GORMLIN_PROCCHECK_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(cmd.Process.Pid)
	held, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(held)

	image, err := processImageIdentity(pid)
	self, _ := os.Executable()
	if err != nil || normalizeExecutableIdentity(image) != normalizeExecutableIdentity(self) {
		t.Fatalf("live child: image=%q err=%v, want %q", image, err, self)
	}

	_ = stdin.Close()
	if ev, err := windows.WaitForSingleObject(held, 10_000); ev != windows.WAIT_OBJECT_0 {
		t.Fatalf("child did not exit: event=%d err=%v", ev, err)
	}
	_, err = processImageIdentity(pid)
	t.Logf("exited child, object held open: %v", err)
	if !errors.Is(err, errChildExited) || !errors.Is(err, windows.ERROR_GEN_FAILURE) {
		t.Fatalf("exited child: err=%v, want errChildExited wrapping ERROR_GEN_FAILURE", err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("helper exit code 7 was not observed")
	}
}
