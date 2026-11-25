package bridge

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCloseTimeoutLogsActiveRegularAndRecoveryCallbacks(t *testing.T) {
	var logs bytes.Buffer
	lanes := NewLanes(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	block := func(context.Context) {
		started <- struct{}{}
		<-release
	}
	if ok, rejection := lanes.Submit(seam.LaneCommand, "regular-corr", block); !ok || rejection != nil {
		t.Fatalf("Submit: %v %v", ok, rejection)
	}
	if ok, rejection := lanes.SubmitRecovery(seam.LaneDiagnostic, "recovery-corr", block); !ok || rejection != nil {
		t.Fatalf("SubmitRecovery: %v %v", ok, rejection)
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("callback did not start")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := lanes.Close(ctx); err == nil {
		t.Fatal("Close unexpectedly settled blocked callbacks")
	}
	if got := logs.String(); !strings.Contains(got, "close.unsettled") ||
		!strings.Contains(got, "regular-corr") || !strings.Contains(got, "recovery-corr") {
		t.Fatalf("timeout log lacks active callback identities: %s", got)
	}

	close(release)
	settledCtx, settledCancel := context.WithTimeout(context.Background(), time.Second)
	defer settledCancel()
	if err := lanes.Close(settledCtx); err != nil {
		t.Fatalf("Close after releasing callbacks: %v", err)
	}
	if got := logs.String(); strings.Count(got, "job.settled") != 2 {
		t.Fatalf("settlement logs = %d, want two: %s", strings.Count(got, "job.settled"), got)
	}
}
