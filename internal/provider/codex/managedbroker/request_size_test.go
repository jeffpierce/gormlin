package managedbroker

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestTurnStartRequestBudgetAllowsImageBearingHistory(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	owner := &Coordinator{log: logger}
	p := &Participant{broker: &broker{owner: owner}, closing: true, done: make(chan struct{}), callSlot: make(chan struct{}, 1)}
	params := map[string]any{"threadId": "thread", "input": []any{map[string]string{
		"type": "image", "url": "data:image/png;base64," + strings.Repeat("A", 600*1024),
	}}}
	err := p.Do(context.Background(), appserver.MethodTurnStart, params, nil)
	if got := protocolCause(t, err); got != "participant_unavailable" {
		t.Fatalf("600 KiB image-bearing request stopped at %q, want request serialization to pass", got)
	}
	if appserver.MaxRequestParamsBytes <= 600*1024 || appserver.MaxRequestParamsBytes >= appserver.MaxFrameBytes {
		t.Fatalf("request/frame limits inconsistent: request=%d frame=%d", appserver.MaxRequestParamsBytes, appserver.MaxFrameBytes)
	}
}

func TestTurnStartRequestRejectsBeyondFrameBudgetWithDistinctCause(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	owner := &Coordinator{log: logger}
	p := &Participant{broker: &broker{owner: owner}, closing: true, done: make(chan struct{}), callSlot: make(chan struct{}, 1)}
	params := map[string]any{"threadId": "thread", "input": []any{map[string]string{
		"type": "image", "url": "data:image/png;base64," + strings.Repeat("A", appserver.MaxRequestParamsBytes),
	}}}
	if got := protocolCause(t, p.Do(context.Background(), appserver.MethodTurnStart, params, nil)); got != "request_payload_too_large" {
		t.Fatalf("oversize request cause=%q, want request_payload_too_large", got)
	}
}

func protocolCause(t *testing.T, err error) string {
	t.Helper()
	var typed seam.TypedError
	if err == nil || !errors.As(err, &typed) {
		t.Fatalf("expected typed protocol error, got %v", err)
	}
	return typed.UnderlyingCause.Type
}
