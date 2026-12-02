//go:build windows

package jobprocess

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// lockedBuffer is a log sink the observer goroutines may write concurrently.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type capture struct {
	mu  sync.Mutex
	out strings.Builder
}

func (c *capture) sink(_ seam.JobOutputSource, b []byte) { c.mu.Lock(); c.out.Write(b); c.mu.Unlock() }
func (c *capture) text() string                          { c.mu.Lock(); defer c.mu.Unlock(); return c.out.String() }

func wslPath(t *testing.T) string {
	t.Helper()
	wsl := filepath.Join(os.Getenv("SystemRoot"), "System32", "wsl.exe")
	if _, err := os.Stat(wsl); err != nil {
		t.Skip("wsl.exe not installed")
	}
	return wsl
}

func startOwned(t *testing.T, l *Launcher, exe string, out *capture, args ...string) *process {
	t.Helper()
	p, err := l.Start(context.Background(), seam.JobProcessSpec{Executable: exe, Args: args, Env: os.Environ()}, out.sink)
	if err != nil {
		t.Fatalf("launch %s: %v", exe, err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p.(*process)
}

func waitText(t *testing.T, out *capture, want string, bound time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(bound); !strings.Contains(out.text(), want); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("output never showed %q; got %q", want, out.text())
		}
	}
}

// jobMembers opens every current member of p's job (SYNCHRONIZE and query).
func jobMembers(t *testing.T, p *process) []seenMember {
	t.Helper()
	var m memberCensus
	p.noteMembers(&m)
	t.Cleanup(m.close)
	return m.seen
}

// The reported failure: with Gormlin carrying the Store pwsh's package
// identity, a wsl.exe root inherited it, and the WSL client's re-launch to
// drop it failed with ERROR_PROCESS_NOT_IN_JOB whenever no PowerShell Desktop
// AppX container existed. The root is now created without the host's
// identity, so no member of the WSL client tree carries one.
func TestWSLRootRunsWithoutHostIdentity(t *testing.T) {
	wsl := wslPath(t)
	logs := &lockedBuffer{}
	l := NewWithLogger(slog.New(slog.NewTextHandler(logs, nil)))
	out := &capture{}
	p := startOwned(t, l, wsl, out, "-e", "sh", "-c", "echo started; sleep 2; echo done")
	waitText(t, out, "started", 30*time.Second)
	members := jobMembers(t, p)
	var described []string
	for _, m := range members {
		described = append(described, m.describe())
		if hostPackaged() && m.packaged {
			t.Errorf("member %s carries the host's package identity", m.describe())
		}
	}
	t.Logf("host_packaged=%v wsl tree: %s", hostPackaged(), strings.Join(described, "; "))
	if !inJob(p.root, p.job) {
		t.Fatal("wsl root is not in its job")
	}
	exit := waitExit(t, p)
	if exit.RootExitCode == nil || *exit.RootExitCode != 0 || !strings.Contains(out.text(), "done") {
		t.Fatalf("wsl root exit=%v output=%q\n%s", exit.RootExitCode, out.text(), logs.String())
	}
	if hostPackaged() && !strings.Contains(logs.String(), "desktop_policy=enable_process_tree") {
		t.Fatalf("creation log does not name the policy:\n%s", logs.String())
	}
	for i := 0; i < 3; i++ {
		echo := &capture{}
		q := startOwned(t, l, wsl, echo, "-e", "echo", "wsl-root-ok")
		exit := waitExit(t, q)
		t.Logf("echo attempt=%d exit=%d output=%q", i, derefExit(exit), echo.text())
		if exit.RootExitCode == nil || *exit.RootExitCode != 0 || strings.TrimSpace(echo.text()) != "wsl-root-ok" {
			t.Fatalf("wsl echo failed:\n%s", logs.String())
		}
	}
}

// Cancel still stops the whole WSL client tree.
func TestWSLRootTerminateStopsClientTree(t *testing.T) {
	wsl := wslPath(t)
	out := &capture{}
	p := startOwned(t, NewWithLogger(nil), wsl, out, "-e", "sh", "-c", "echo started; sleep 60")
	waitText(t, out, "started", 30*time.Second)
	members := jobMembers(t, p)
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	exit := waitExit(t, p)
	if !exit.GroupEmpty {
		t.Fatalf("group not empty after terminate: %+v", exit)
	}
	for _, m := range members {
		if m.handle == 0 {
			continue
		}
		if r, err := windows.WaitForSingleObject(m.handle, 1000); err != nil || r != windows.WAIT_OBJECT_0 {
			t.Errorf("member %s did not signal after terminate: wait=%d err=%v", m.describe(), r, err)
		}
	}
	t.Logf("terminated %d members, all ended", len(members))
}

// A nonzero root exit logs the member census and decodes an NTSTATUS.
func TestNonzeroExitLogsMemberCensus(t *testing.T) {
	logs := &lockedBuffer{}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, nil))), cmd, &capture{}, "/c", "exit", "-1073741819")
	waitExit(t, p)
	text := logs.String()
	if !strings.Contains(text, "job root exited nonzero; member census") || !strings.Contains(text, "root_exit_hex=0xC0000005") ||
		!strings.Contains(text, "cmd.exe") || !strings.Contains(text, "root_exit_message=") {
		t.Fatalf("census receipt missing or incomplete:\n%s", text)
	}
	t.Log(text)
}

func waitExit(t *testing.T, p *process) seam.JobProcessExit {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	exit, err := p.Wait(ctx)
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	return exit
}

func derefExit(e seam.JobProcessExit) int64 {
	if e.RootExitCode == nil {
		return -1
	}
	return *e.RootExitCode
}
