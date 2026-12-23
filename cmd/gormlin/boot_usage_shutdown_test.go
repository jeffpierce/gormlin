package main

import (
	"bytes"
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
	if code := shutdown(slog.New(slog.NewTextHandler(&logbuf, nil)), h, diag.NewFileSinkSlot(nil, "", ""), stderr); code != exitOK {
		t.Fatalf("shutdown code = %d: %s", code, logbuf.String())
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
