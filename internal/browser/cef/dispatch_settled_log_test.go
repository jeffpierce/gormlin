package cef

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type opaqueStageFeedError struct{}

func (opaqueStageFeedError) Error() string { return "the stage guard rejected a stale event" }
func (opaqueStageFeedError) Unwrap() error { return ErrStageFeedSuperseded }

func TestStageFeedSupersededDispatchIsDebugBySentinel(t *testing.T) {
	var out bytes.Buffer
	h := &Host{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	err := opaqueStageFeedError{}
	h.logSettled(&doRequest{ctx: context.Background(), queuedAt: time.Now()}, err, false)
	if !strings.Contains(out.String(), "level=DEBUG") || strings.Contains(out.String(), "level=WARN") || !strings.Contains(out.String(), "cause=superseded") {
		t.Fatalf("superseded dispatch level: %s", out.String())
	}
}
