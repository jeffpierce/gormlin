package message

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	err    error
	writes []seam.InboxState
}

func (s *attemptInboxFailingStore) FinishInbox(_ context.Context, ids []seam.OpaqueID, _ seam.OpaqueID, state seam.InboxState, _ string) error {
	if len(ids) == 0 {
		return nil
	}
	s.writes = append(s.writes, state)
	return s.err
}

func TestUnaccountedInboxWriteDoesNotChangeProviderTerminal(t *testing.T) {
	for _, complete := range []bool{true, false} {
		name := "provider_failed"
		if complete {
			name = "provider_completed"
		}
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			log, ring := pagedLog(&logs)
			writeErr := &attemptInboxWriteTimeout{}
			providerErr := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider,
				UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "provider_rejected", ProviderStatus: "400"}}
			calls := 0
			adapter := instrumented(log, func(_ context.Context, u *diag.Unit, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				calls++
				started := true
				if !complete {
					u.SetEffect(seam.EffectObserved)
					u.SetCause(provider.DurableCause(providerErr))
					return seam.DispatchOutcome{Started: &started, Failure: &providerErr}, providerErr
				}
				u.SetEffect(seam.EffectCommitted)
				out := seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted}
				return out, sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, Terminal: true})
			})
			store := &attemptInboxFailingStore{fakeStore: &fakeStore{}, err: writeErr}
			out, err := runProviderAttemptWithInbox(adapter, log, store)
			wantState, wantPages := seam.InboxStateDelivered, 1
			if !complete {
				wantState, wantPages = seam.InboxStateFailed, 2
			}
			var gotProviderErr seam.TypedError
			if calls != 1 || (out.TerminalEventType == seam.StreamMessageCompleted) != complete ||
				(complete && err != nil) || (!complete && (!errors.As(err, &gotProviderErr) || gotProviderErr.Code != providerErr.Code)) {
				t.Fatalf("terminal=%v err=%v calls=%d; want unchanged provider result and one call", out.TerminalEventType, err, calls)
			}
			if len(store.writes) != 1 || store.writes[0] != wantState {
				t.Fatalf("inbox writes=%v; want one %s settlement", store.writes, wantState)
			}
			assertInboxWriteDiagnostic(t, &logs, ring, wantPages)
		})
	}
}

func assertInboxWriteDiagnostic(t *testing.T, logs *bytes.Buffer, ring *diag.Ring, wantPages int) {
	t.Helper()
	inbox := byKind(t, logs, unitKindInboxDelivery)
	if len(inbox) != 1 || inbox[0]["outcome"] != "failed" || inbox[0]["level"] != "ERROR" {
		t.Fatalf("want one inbox ERROR: %v", inbox)
	}
	cause, _ := inbox[0]["cause"].(map[string]any)
	if cause["type"] != "inbox_write_failed" || !strings.Contains(logs.String(), "private inbox storage detail") {
		t.Fatalf("expected safe root cause and logged storage cause: %v", inbox[0])
	}
	rows, _, _, _, _ := ring.Snapshot(0, 100)
	found := 0
	for _, row := range rows {
		if row.ErrorType == "inbox_write_failed" {
			found++
		}
		if strings.Contains(fmt.Sprintf("%+v", row), "private inbox storage detail") {
			t.Fatalf("storage cause appeared in Recent Problems: %+v", row)
		}
	}
	if found != 1 || pages(ring) != wantPages {
		t.Fatalf("inbox alert rows=%d, total unit alert rows=%d; want 1 and %d", found, pages(ring), wantPages)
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
