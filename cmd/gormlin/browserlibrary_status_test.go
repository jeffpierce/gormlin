package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBrowserStateRouteHidesTransientSessionSaveMessage(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	b.libraryStore = browserlibrary.NewStore(h, nil)
	if _, err := b.libraryStore.QueueSession(context.Background(), browserlibrary.Snapshot{
		Tabs:     []seam.BrowserTab{{ID: "pending", URL: "https://example.test/"}},
		ActiveID: "pending",
	}); err != nil {
		t.Fatal(err)
	}

	result, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionSave == nil || result.SessionSave.State != "pending" {
		t.Fatalf("browser state route lost pending session status: %+v", result.SessionSave)
	}
	if result.SessionSave.Message != "" {
		t.Fatalf("browser state route exposed transient message %q", result.SessionSave.Message)
	}
	if _, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState}); err != nil {
		t.Fatal(err)
	}
	if count := strings.Count(logs.String(), "browser session save pending"); count != 1 {
		t.Fatalf("pending state poll logged %d times, want one: %s", count, logs.String())
	}
}

func TestBrowserStateRouteHidesRestartSnapshotFailureMessage(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	b.libraryStore = browserlibrary.NewStore(h, nil)
	b.persistence.preparation = &browserClosePreparation{observation: browserClosePreparationObservation{Error: errors.New("retained queue failure")}}

	result, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
	if err != nil {
		t.Fatal(err)
	}
	if result.SessionSave == nil || result.SessionSave.State != "failed" {
		t.Fatalf("browser state route lost failed session status: %+v", result.SessionSave)
	}
	if result.SessionSave.Message != "" {
		t.Fatalf("browser state route exposed restart snapshot detail %q", result.SessionSave.Message)
	}
	if _, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState}); err != nil {
		t.Fatal(err)
	}
	logged := logs.String()
	if count := strings.Count(logged, "browser restart snapshot queue failed"); count != 1 {
		t.Fatalf("snapshot queue failure poll logged %d times, want one: %s", count, logged)
	}
	if !strings.Contains(logged, `level=INFO msg="browser restart snapshot queue failed"`) || !strings.Contains(logged, "receipt=true") || !strings.Contains(logged, `cause="retained queue failure"`) {
		t.Fatalf("snapshot queue failure log lacks INFO receipt and cause: %s", logged)
	}
}
