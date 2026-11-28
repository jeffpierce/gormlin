package anthropic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitEvents records events of the given kinds. The unit listener is
// process-wide, so tests that use it do not run in parallel.
func unitEvents(t *testing.T, kinds ...string) func() []diag.UnitEvent {
	t.Helper()
	var mu sync.Mutex
	var got []diag.UnitEvent
	diag.SetUnitListener(func(ev diag.UnitEvent) {
		for _, kind := range kinds {
			if ev.Kind == kind {
				mu.Lock()
				got = append(got, ev)
				mu.Unlock()
			}
		}
	})
	t.Cleanup(func() { diag.SetUnitListener(nil) })
	return func() []diag.UnitEvent {
		mu.Lock()
		defer mu.Unlock()
		return append([]diag.UnitEvent(nil), got...)
	}
}

func eventFields(ev diag.UnitEvent) map[string]string {
	out := make(map[string]string, len(ev.Fields))
	for _, f := range ev.Fields {
		out[f.Key] = fmt.Sprint(f.Value.Any())
	}
	return out
}

// streamFailureEvent settles one stream failure in a fresh unit.
func streamFailureEvent(t *testing.T, ctx context.Context, decodeErr, observeErr error) diag.UnitEvent {
	t.Helper()
	events := unitEvents(t, "test.anthropic")
	func() {
		err := errors.Join(decodeErr, observeErr)
		_, u := diag.StartUnit(context.Background(), nil, diag.UnitSpec{Kind: "test.anthropic", Module: "provider.anthropic"})
		defer u.End(&err)
		noteStreamDecodeFailure(u, ctx, decodeErr, observeErr, nil)
	}()
	got := events()
	if len(got) != 1 {
		t.Fatalf("events = %d, want 1", len(got))
	}
	return got[0]
}

// A Stop that cancels the read is a cancellation; a broken stream or a lost
// usage record fails the attempt.
func TestStreamDecodeFailureOutcomes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ev := streamFailureEvent(t, ctx, fmt.Errorf("decode stream: %w", context.Canceled), nil); ev.Outcome != seam.UnitOutcomeCancelled {
		t.Fatalf("cancelled read outcome = %q", ev.Outcome)
	}
	if ev := streamFailureEvent(t, ctx, errors.Join(context.Canceled, errors.New("independent decode failure")), nil); ev.Outcome != seam.UnitOutcomeFailed {
		t.Fatalf("joined independent failure outcome = %q", ev.Outcome)
	}
	ev := streamFailureEvent(t, ctx, context.Canceled, errors.New("usage persistence failed"))
	if ev.Outcome != seam.UnitOutcomeFailed || eventFields(ev)["usage_observation_error"] != "usage persistence failed" {
		t.Fatalf("lost usage record: outcome=%q fields=%v", ev.Outcome, eventFields(ev))
	}
}

// adapter_outcome.go:24 used to rebuild the refusal and drop the encoder's
// error; both now stay reachable, and nothing is sent.
func TestPreflightRefusalKeepsTheEncoderError(t *testing.T) {
	events := unitEvents(t, UnitKindAttempt)
	leaf := errors.New("image decode: unexpected EOF")
	encErr := fmt.Errorf("turn 3 block 1: %w", errors.Join(&provider.RequestRefusal{Provider: "codec", Reason: "image_too_large", Detail: "8MB"}, leaf))
	adapter := NewAdapter("b", nil, preflightCodec(func(seam.DispatchRequest) ([]byte, error) { return nil, encErr }), nil, nil)
	out, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Credential: betaCredential{}}, &thinkingSink{})
	var refusal *provider.RequestRefusal
	if !errors.As(err, &refusal) || refusal.Provider != "anthropic" || refusal.Reason != "image_too_large" || !errors.Is(err, leaf) {
		t.Fatalf("refusal = %+v, err = %v", refusal, err)
	}
	if out.Started == nil || *out.Started {
		t.Fatalf("started = %v", out.Started)
	}
	got := events()
	if len(got) != 1 || got[0].Outcome != seam.UnitOutcomeRefused || got[0].Effect != seam.EffectNone ||
		got[0].Cause.Type != "request_refused:image_too_large" || got[0].Level != slog.LevelInfo {
		t.Fatalf("events = %+v", got)
	}
}

// A replayed rejection ends its attempt superseded; the replay is its own
// attempt, which completes, counts its SSE frames and writes no frame lines.
func TestRecoveredDispatchWritesOneEventPerAttempt(t *testing.T) {
	events := unitEvents(t, UnitKindAttempt)
	replies := []struct {
		status int
		body   string
	}{
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 2048 > 1024, which is the maximum allowed number of output tokens for claude-events-test"}}`},
		{200, okSSE("end_turn")},
	}
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reply := replies[n]
		n++
		w.Header().Set("request-id", fmt.Sprintf("req-%d", n))
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	defer server.Close()
	adapter := NewAdapterAtBase("b", server.Client(), server.URL, preflightCodec(func(seam.DispatchRequest) ([]byte, error) {
		return []byte(`{"model":"claude-events-test","max_tokens":2048,"stream":true,"messages":[]}`), nil
	}), NewSSECodec(nil), nil)
	_, err := adapter.Dispatch(context.Background(), seam.DispatchRequest{Credential: betaCredential{},
		Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "op-1"}},
		Binding: seam.BindingCoordinate{AccountID: "account-events-test", VendorModelID: "claude-events-test"}}, &thinkingSink{})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	got := events()
	if len(got) != 2 {
		t.Fatalf("events = %d, want 2", len(got))
	}
	first, second := got[0], got[1]
	if first.Outcome != seam.UnitOutcomeSuperseded || first.Effect != seam.EffectObserved || eventFields(first)["recovery"] == "" {
		t.Fatalf("first attempt = %+v", first)
	}
	if second.Outcome != seam.UnitOutcomeCompleted || second.Effect != seam.EffectCommitted || second.TraceID != first.TraceID ||
		second.OperationID != "op-1" || second.Dropped != 0 || second.MustRecord {
		t.Fatalf("second attempt = %+v", second)
	}
	fields := eventFields(second)
	if fields["attempt"] != "2" || countOf(second, "sse_frames") != 5 || fields["request_id"] != "req-2" {
		t.Fatalf("second attempt fields = %v", fields)
	}
}

func countOf(ev diag.UnitEvent, name string) int64 {
	for _, c := range ev.Counts {
		if c.Name == name {
			return c.N
		}
	}
	return -1
}
