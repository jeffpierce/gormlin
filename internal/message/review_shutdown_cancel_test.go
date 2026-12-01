package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Review of gormlin_bugs:547: a host shutdown that cancels a running turn is
// not a requested cancel. The adapter's context carries the host_shutdown
// cause, no CancelRequest, and a unit ended under it names the shutdown and
// is not written as the operator's INFO receipt.
func TestReviewShutdownIsNotARequestedCancel(t *testing.T) {
	store := newFakeStore()
	entered := make(chan struct{})
	type seen struct {
		ctx context.Context
	}
	got := make(chan seen, 1)
	adapter := &fakeAdapter{bindingID: testBindingID, behavior: func(ctx context.Context, _ seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		close(entered)
		<-ctx.Done()
		got <- seen{ctx}
		return seam.DispatchOutcome{}, ctx.Err()
	}}
	done := make(chan seam.OpaqueID, 1)
	a := newTestAuthority(t, store, adapter, &fakeResolver{}, func(id seam.OpaqueID) { done <- id })
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	if _, err := a.Send(context.Background(), newTestCommand("conversation", "head", 1), &fakeSink{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("dispatch did not start")
	}
	a.requestShutdownCancellation()
	var s seen
	select {
	case s = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel the dispatch context")
	}
	if req, ok := seam.RequestedCancelOf(s.ctx); ok {
		t.Fatalf("shutdown read as a requested cancel: %+v", req)
	}
	cause := context.Cause(s.ctx)
	if !errors.Is(cause, context.Canceled) || !strings.Contains(cause.Error(), "shut down") {
		t.Fatalf("shutdown cause = %v", cause)
	}
	// A unit that ends cancelled under that context: not the INFO receipt.
	for _, withCause := range []bool{false, true} {
		var logs bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		_, u := diag.StartUnit(s.ctx, log, diag.UnitSpec{Kind: "provider.test.attempt", Module: seam.ModuleMessage})
		u.SetEffect(seam.EffectUnknown)
		err := error(context.Canceled)
		if withCause {
			err = context.Cause(s.ctx)
		}
		u.End(&err)
		text := logs.String()
		t.Logf("withCause=%v: %s", withCause, text)
		if strings.Contains(text, "cancel_requested=true") || strings.Contains(text, "level=INFO") && !strings.Contains(text, "host_shutdown") {
			t.Fatalf("shutdown logged as a requested cancel: %s", text)
		}
	}
}
