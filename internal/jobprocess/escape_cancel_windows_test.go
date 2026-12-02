//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestEscapeScanFailuresWarnOnlyOnStreak(t *testing.T) {
	original := listChildren
	t.Cleanup(func() { listChildren = original })
	var scanErr error
	listChildren = func() (map[uint32][]procEntry, error) { return nil, scanErr }
	logs := &lockedBuffer{}
	p := &process{log: slog.New(slog.NewTextHandler(logs, nil)), escapes: &escapeTracker{}}
	var w escapeWatch
	for i := 1; i <= 8; i++ {
		scanErr = fmt.Errorf("scan cause %d", i)
		if i == 5 {
			scanErr = nil
		}
		p.watchEscapes(&w)
		want := 0
		if i >= 3 {
			want++
		}
		if i >= 8 {
			want++
		}
		got := strings.Count(logs.String(), "level=WARN")
		if got != want {
			t.Errorf("scan %d WARN count=%d; want %d:\n%s", i, got, want, logs.String())
		}
	}
	if got := strings.Count(logs.String(), "job escape check recovered"); got != 1 {
		t.Errorf("recovery count=%d: %s", got, logs.String())
	}
	for _, i := range []int{1, 2, 3, 4, 6, 7, 8} {
		if !strings.Contains(logs.String(), fmt.Sprintf("scan cause %d", i)) {
			t.Errorf("scan cause %d lost", i)
		}
	}
}

func TestEscapeScanWarnsAtThirtySeconds(t *testing.T) {
	logs := &lockedBuffer{}
	p := &process{log: slog.New(slog.NewTextHandler(logs, nil))}
	var w escapeWatch
	start := time.Unix(100, 0)
	p.recordEscapeScan(&w, start, errors.New("first failure"))
	p.recordEscapeScan(&w, start.Add(30*time.Second), errors.New("second failure"))
	p.recordEscapeScan(&w, start.Add(31*time.Second), errors.New("third failure"))
	if raw := logs.String(); strings.Count(raw, "level=WARN") != 1 || !strings.Contains(raw, "second failure") {
		t.Fatal(raw)
	}
}

func TestEscapeTerminationReportsSurvivorAndWin32Cause(t *testing.T) {
	logs := &lockedBuffer{}
	cmd := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	p := startOwned(t, NewWithLogger(slog.New(slog.NewTextHandler(logs, nil))), cmd, &capture{}, "/c", "ping -n 30 127.0.0.1 >nul")
	// An unsignaled event is a safe stand-in for a descendant which cannot
	// be terminated: the native wait works, but TerminateProcess rejects it.
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	pid := ^uint32(0) // no native process will be affected by the stand-in
	n := &treeNode{pid: pid, image: "test-survivor", handle: event, escaped: true, listed: true}
	p.escapes.mu.Lock()
	p.escapes.nodes[pid] = n
	p.escapes.escapes = append(p.escapes.escapes, n)
	p.escapes.mu.Unlock()
	var remaining windows.Handle
	current := windows.CurrentProcess()
	if err := windows.DuplicateHandle(current, event, current, &remaining, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.SetEvent(remaining); _ = windows.CloseHandle(remaining) })
	if err := p.Terminate(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw := logs.String()
	if strings.Count(raw, "job escaped descendants survived termination") != 1 ||
		!strings.Contains(raw, "TerminateProcess") || !strings.Contains(raw, "os_error=") {
		t.Errorf("expected one survivor ERROR with native cause:\n%s", raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	exit, err := p.Wait(ctx)
	if err != nil || !exit.RootExited || exit.GroupEmpty || !contains(exit.EscapedSurvived, n.name()) {
		t.Fatalf("want bounded exit evidence with group still unconfirmed and the survivor named: %+v err=%v\n%s", exit, err, logs.String())
	}
	// Closing the host's observer handles must leave the survivor alone.
	if !p.EscapedCancellationObserved() {
		t.Fatal("qualified bounded observation unavailable")
	}
	if err := p.ReleaseEscapedCancellationHandles(); err != nil {
		t.Fatal(err)
	}
	if r, err := windows.WaitForSingleObject(remaining, 0); err != nil || r != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("observer release affected survivor: wait=%d err=%v", r, err)
	}
	if strings.Count(logs.String(), "level=ERROR") != 1 {
		t.Fatalf("expected one ERROR for the survivor:\n%s", logs.String())
	}
}
