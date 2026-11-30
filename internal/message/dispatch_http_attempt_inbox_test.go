package message

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type attemptInboxWriteTimeout struct{}

func (*attemptInboxWriteTimeout) Error() string   { return "private inbox storage detail (synthetic)" }
func (*attemptInboxWriteTimeout) Timeout() bool   { return true }
func (*attemptInboxWriteTimeout) Temporary() bool { return true }

type attemptInboxFailingStore struct {
	*fakeStore
	seam.InboxStore
	err       error
	failFirst bool
	writes    []seam.InboxState
}

func (s *attemptInboxFailingStore) FinishInbox(_ context.Context, ids []seam.OpaqueID, _ seam.OpaqueID, state seam.InboxState, _ string) error {
	if len(ids) == 0 {
		return nil
	}
	s.writes = append(s.writes, state)
	if s.failFirst && len(s.writes) > 1 {
		return nil
	}
	return s.err
}

func TestProviderAttemptRecordsInboxWriteFailureWithoutResending(t *testing.T) {
	for _, complete := range []bool{true, false} {
		name, wantEffect := "unconfirmed", "unknown"
		if complete {
			name, wantEffect = "completed", "committed"
		}
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			log, ring := pagedLog(&logs)
			writeErr := &attemptInboxWriteTimeout{}
			calls := 0
			adapter := instrumented(log, func(_ context.Context, u *diag.Unit, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				calls++
				if calls != 1 {
					t.Fatal("a local inbox write failure resent the provider request")
				}
				started := true
				out := seam.DispatchOutcome{Started: &started}
				// Keep the adapter's event independent from the owner's write.
				u.SetEffect(seam.EffectObserved)
				if complete {
					u.SetEffect(seam.EffectCommitted)
					out.TerminalEventType = seam.StreamMessageCompleted
					if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, Terminal: true}); err != nil {
						return out, err
					}
				}
				return out, nil
			})
			store := &attemptInboxFailingStore{fakeStore: &fakeStore{}, err: writeErr}
			out, err := runProviderAttemptWithInbox(adapter, log, store)
			if !errors.Is(err, writeErr) || calls != 1 || (out.TerminalEventType == seam.StreamMessageCompleted) != complete {
				t.Fatalf("terminal=%v err=%v provider calls=%d; want intact terminal, original inbox error and one call", out.TerminalEventType, err, calls)
			}
			if len(store.writes) != 1 || store.writes[0] != seam.InboxStateDelivered {
				t.Fatalf("inbox writes=%v; want one delivery write without contradictory failure settlement", store.writes)
			}
			owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
			if len(owners) != 1 || len(children) != 1 || children[0]["outcome"] != "completed" {
				t.Fatalf("want one owner and one completed adapter: owners=%v children=%v", owners, children)
			}
			owner := owners[0]
			cause, _ := owner["cause"].(map[string]any)
			if owner["outcome"] != "failed" || owner["level"] != "ERROR" || owner["effect_state"] != wantEffect ||
				cause["type"] != "inbox_write_failed" || pages(ring) != 1 {
				t.Fatalf("owner=%v unit alert rows=%d; want failed/ERROR, effect %s, local inbox cause and one alert", owner, pages(ring), wantEffect)
			}
			if strings.Contains(logs.String(), writeErr.Error()) || strings.Contains(logs.String(), "inbox terminal retention failed") {
				t.Fatal("logs exposed storage details or reported the failed inbox settlement twice")
			}
		})
	}
}

func TestProviderAttemptKeepsProviderAndDeferredInboxFailureDistinct(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedLog(&logs)
	writeErr := &attemptInboxWriteTimeout{}
	store := &attemptInboxFailingStore{fakeStore: &fakeStore{}, err: writeErr, failFirst: true}
	providerErr := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
		UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "provider_rejected", ProviderStatus: "400"}}
	adapter := instrumented(log, func(_ context.Context, u *diag.Unit, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		u.SetEffect(seam.EffectObserved)
		u.SetCause(provider.DurableCause(providerErr))
		return seam.DispatchOutcome{Failure: &providerErr,
			Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "400"}}}, providerErr
	})
	_, err := runProviderAttemptWithInbox(adapter, log, store)
	var typed seam.TypedError
	if !errors.Is(err, writeErr) || !errors.As(err, &typed) || typed.UnderlyingCause.Type != "provider_rejected" {
		t.Fatalf("error = %v; want both the inbox and provider errors", err)
	}
	if len(store.writes) != 2 || store.writes[0] != seam.InboxStateFailed || store.writes[1] != seam.InboxStateFailed {
		t.Fatalf("inbox writes=%v; finalization may retry the same Failed settlement", store.writes)
	}
	owners, children := byKind(t, &logs, UnitKindProviderAttempt), byKind(t, &logs, "provider.fake.attempt")
	if len(owners) != 1 || len(children) != 1 || children[0]["outcome"] != "failed" || pages(ring) != 2 {
		t.Fatalf("want the owner and adapter to each page for their own failure: owners=%v children=%v rows=%d", owners, children, pages(ring))
	}
	cause, _ := owners[0]["cause"].(map[string]any)
	chain, _ := cause["chain"].([]any)
	if cause["type"] != "inbox_write_failed" || len(chain) != 1 ||
		!strings.Contains(chain[0].(string), "provider_rejected") || owners[0]["cause_event_id"] != nil {
		t.Fatalf("owner=%v; want local cause with companion provider cause, not a folded alert", owners[0])
	}
	if strings.Contains(logs.String(), writeErr.Error()) || strings.Contains(logs.String(), "inbox terminal retention failed") {
		t.Fatal("logs exposed storage details or reported the failed inbox settlement twice")
	}
}

func runProviderAttemptWithInbox(adapter seam.ProviderAdapter, log *slog.Logger, store seam.MessageStore) (seam.DispatchOutcome, error) {
	a := &Authority{requestPacer: newProviderPacer(0), log: log, store: store, counts: make(map[seam.Outcome]int)}
	op := &opState{operationID: "op", traceID: "trace", commandID: "cmd",
		configRevision: seam.ConfigRevisionInt(9), inboxStartItems: []seam.OpaqueID{"queued"}}
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: "acct", RouteInstanceID: "route",
		RouteGeneration: 1, RouteTypeID: "RT-ANTHROPIC-API-MESSAGES"}, Command: seam.SendCommand{MessageID: "m"}}
	down := newSequencedSink(&fakeSink{}, op.configRevision, op, seam.SendCommand{CommandID: op.commandID, MessageID: "m"}, "s")
	job := &dispatchJob{op: op}
	out, err := a.dispatchWithHTTPRetry(context.Background(), job, adapter, req, down, down)
	a.finalize(job, seam.OutcomeFailed, nil)
	return out, err
}
