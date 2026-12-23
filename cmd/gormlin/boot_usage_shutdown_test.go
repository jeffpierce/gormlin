package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// shutdownWithHeldUsageLine refuses one usage line by putting a file where the
// usage folder belongs, then runs the host's shutdown. free takes the file away
// first, so the last attempt can succeed.
func shutdownWithHeldUsageLine(t *testing.T, free bool) (saved int, log string) {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(root, "usage")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	line := usagelog.Line{Kind: usagelog.KindRequest, At: at, Request: &usagelog.Request{Attempt: "attempt-exit", Operation: "operation-exit"}}
	if written, err := h.Usage.Append(line); err != nil || written {
		t.Fatalf("append = %v, %v; want a held line", written, err)
	}
	// Background work may still append while the homes close.
	h.Go("a last usage writer", func(stop <-chan struct{}) {
		<-stop
		late := line
		late.Request = &usagelog.Request{Attempt: "attempt-late", Operation: "operation-late"}
		if _, err := h.Usage.Append(late); err != nil {
			t.Errorf("late append: %v", err)
		}
		if free {
			if err := os.Remove(blocker); err != nil {
				t.Error(err)
			}
		}
	})
	var logbuf bytes.Buffer
	stderr := diag.NewAsyncSink(slog.NewTextHandler(io.Discard, nil), 4)
	released := false
	code := shutdown(slog.New(slog.NewTextHandler(&logbuf, nil)), h, diag.NewFileSinkSlot(nil, "", ""), stderr, func() { released = true })
	if code != exitOK || !released || !mayReleaseProfile(h) {
		t.Fatalf("shutdown code = %d released = %v: %s", code, released, logbuf.String())
	}
	if free {
		if err := h.Files.ReadJSONL(usagelog.Path(at), func([]byte) error { saved++; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return saved, logbuf.String()
}

// gormlin_bugs:438: a line its month file refused was lost at an orderly exit.
func TestShutdownWritesHeldUsageLinesAfterTheLastWriter(t *testing.T) {
	saved, log := shutdownWithHeldUsageLine(t, true)
	if saved != 2 {
		t.Fatalf("saved lines = %d, want both held lines: %s", saved, log)
	}
	receipt := strings.Index(log, "stage=usage-held-lines written=2 lost=0")
	if receipt < 0 || receipt < strings.Index(log, "stage=homes-close") || receipt > strings.Index(log, "stage=shutdown-diag") {
		t.Fatalf("held-line receipt missing or out of order: %s", log)
	}
}

func TestShutdownCountsUsageLinesItCouldNotWrite(t *testing.T) {
	_, log := shutdownWithHeldUsageLine(t, false)
	if strings.Count(log, "stage=usage-held-lines written=0 lost=2") != 1 {
		t.Fatalf("shutdown log does not count the lost lines once: %s", log)
	}
}

// A new owner of the profile appends to the same month file, so the profile
// stays with this process while one of its own usage writes can still land.
func TestShutdownKeepsTheProfileWhileAUsageWriteIsRunning(t *testing.T) {
	line := usagelog.Line{Kind: usagelog.KindRequest, At: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC),
		Request: &usagelog.Request{Attempt: "attempt-stuck", Operation: "operation-stuck"}}
	for name, start := range map[string]func(t *testing.T, h *homes.Homes, stuck chan struct{}){
		"the last write of a held line": func(t *testing.T, h *homes.Homes, stuck chan struct{}) {
			h.Files.SetAppendAfterWriteHook(func(string) error { return errors.New("injected sync failure") })
			if written, err := h.Usage.Append(line); err != nil || written {
				t.Fatalf("append = %v, %v; want a held line", written, err)
			}
			h.Files.SetReadJSONLHook(func(string) error { <-stuck; return nil })
		},
		"another writer": func(t *testing.T, h *homes.Homes, stuck chan struct{}) {
			writing := make(chan struct{})
			h.Files.SetAppendAfterWriteHook(func(string) error { close(writing); <-stuck; return nil })
			ended := make(chan struct{})
			go func() { defer close(ended); _, _ = h.Usage.Append(line) }()
			t.Cleanup(func() { <-ended })
			<-writing
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, err := homes.Open(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			stuck := make(chan struct{})
			start(t, h, stuck)
			var logbuf bytes.Buffer
			released := false
			code := shutdown(slog.New(slog.NewTextHandler(&logbuf, nil)), h, diag.NewFileSinkSlot(nil, "", ""),
				diag.NewAsyncSink(slog.NewTextHandler(io.Discard, nil), 4), func() { released = true })
			allowed := mayReleaseProfile(h) // boot's own deferred releases ask this
			close(stuck)
			if _, err := h.Usage.WriteHeldAtExit(10 * time.Second); err != nil { // the stuck write has ended
				t.Error(err)
			}
			if code != exitFailure || released || allowed || !strings.Contains(logbuf.String(), "profile ownership retained until process exit") {
				t.Fatalf("code=%d released=%v allowed=%v log=%s", code, released, allowed, logbuf.String())
			}
		})
	}
}
