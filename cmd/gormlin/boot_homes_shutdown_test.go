package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestShutdownClosesHomesBeforeOwnershipAndDiagnostics(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logbuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logbuf, nil))
	file := diag.NewFileSinkSlot(nil, "", "")
	stderr := diag.NewAsyncSink(slog.NewTextHandler(io.Discard, nil), 4)
	called := false
	code := shutdown(log, h, file, stderr, func() {
		called = true
		if h.Jobs.AuthorityID() != "" {
			t.Error("ownership released before Homes closed")
		}
	})
	if code != exitOK || !called {
		t.Fatalf("shutdown code=%d callback=%v", code, called)
	}
	text := logbuf.String()
	if homesAt, diagAt := strings.Index(text, "stage=homes-close"), strings.Index(text, "stage=shutdown-diag"); homesAt < 0 || diagAt < 0 || homesAt >= diagAt {
		t.Fatalf("Homes close receipt did not precede diagnostic shutdown: %s", text)
	}
}

func TestBootFailureReportsBusyHomesBeforeOwnershipRelease(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	finish, err := h.Jobs.BeginOwnerOperation(context.Background(), "job")
	if err != nil {
		t.Fatal(err)
	}
	defer finish()
	defer func() { finish(); _ = h.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var logbuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logbuf, nil))
	file := diag.NewFileSinkSlot(nil, "", "")
	stderr := diag.NewAsyncSink(slog.NewTextHandler(io.Discard, nil), 4)
	called := false
	code := failBoot(ctx, log, "headless", context.Canceled, h, file, stderr, cliFlags{noWindow: true}, func() {
		called = true
	})
	if code != exitFailure || called || mayReleaseProfile(h) || !strings.Contains(logbuf.String(), "jobs authority did not drain") {
		t.Fatalf("busy close not reported: code=%d callback=%v log=%s", code, called, logbuf.String())
	}
	if err = h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("busy owner disappeared: %v", err)
	}
}

func TestShutdownRetainsOwnershipWhenHomesBusy(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	finish, err := h.Jobs.BeginOwnerOperation(context.Background(), "job")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { finish(); _ = h.Close() }()
	var logbuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logbuf, nil))
	file := diag.NewFileSinkSlot(nil, "", "")
	stderr := diag.NewAsyncSink(slog.NewTextHandler(io.Discard, nil), 4)
	called := false
	code := shutdown(log, h, file, stderr, func() { called = true })
	if code != exitFailure || called || mayReleaseProfile(h) || !strings.Contains(logbuf.String(), "profile ownership retained until process exit") {
		t.Fatalf("busy shutdown: code=%d callback=%v log=%s", code, called, logbuf.String())
	}
}
