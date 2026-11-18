package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/continuationpolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type overflowContinuationTransport struct {
	effectiveContinuationTransport
	events chan InboundMessage
}

func (t *overflowContinuationTransport) Do(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if method == methodTurnStart {
		t.methods = append(t.methods, method)
		t.params = append(t.params, params)
		return json.RawMessage(`{"turnId":"new-turn"}`), nil
	}
	if method == "thread/turns/list" {
		t.methods = append(t.methods, method)
		t.params = append(t.params, params)
		return json.RawMessage(`{"data":[{"id":"failed-turn","status":"failed","completedAt":123}]}`), nil
	}
	return t.effectiveContinuationTransport.Do(ctx, method, params)
}

func (t *overflowContinuationTransport) Notifications() <-chan InboundMessage { return t.events }

func overflowContinuationEvidence(t *testing.T) seam.ContinuationEvidence {
	t.Helper()
	home, err := seam.NewCodexAccountHomeAffinity("account-1")
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{AccountID: "account-1", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER", ExecutionMode: seam.ExecutionModeNativeAgent, VendorModelID: "model-1"}
	credential := capturedTestCredential{}
	ref, generation := credential.ReferenceID(), credential.Generation()
	failure := seam.NewContextOverflowError("codex.app-server", seam.ContextOverflow{Provider: "codex", ProviderCode: codexContextWindowExceeded}, "overflow")
	failure.UnderlyingCause.ProviderStatus = "turn/completed:failed"
	rec := &seam.Receipt{ReceiptID: "failed-receipt", Outcome: seam.OutcomeFailed, ActualBinding: &binding,
		NativeHome: home, CredentialReferenceID: &ref, CredentialGeneration: &generation, Error: &failure,
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "old-thread", ProviderTurnID: "failed-turn"},
		Continuation:    &seam.ContinuationDecision{NativeHome: home, CredentialSource: credential.SourceIdentity()}}
	return seam.ContinuationEvidence{Binding: binding, Credential: credential, NativeHome: home,
		History: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation", HeadID: "failed-head", Generation: 2},
			Entries:      []seam.TranscriptEntry{{MessageID: "prior-input", Input: seam.TextContent("do not import this history")}},
			Continuation: &seam.ContinuationSnapshot{Receipt: rec}}}
}

// Exercise the real adapter dispatch and classifier with an inert protocol
// transport. No Codex process, credential read or provider effect is possible.
func TestOverflowNextSendResumesExactFailedThread(t *testing.T) {
	for _, mode := range []string{"legacy", "paginated"} {
		t.Run(mode, func(t *testing.T) {
			ev := overflowContinuationEvidence(t)
			decision, failure := continuationpolicy.Decide(context.Background(), ev)
			if failure != nil || decision.Mode != seam.ContinuationResume {
				t.Fatalf("decision=%+v failure=%v", decision, failure)
			}
			ev.Decision = &decision
			raw := json.RawMessage(`{"thread":{"id":"old-thread","historyMode":"` + mode + `","status":{"type":"idle"},"turns":[{"id":"failed-turn","status":"failed","completedAt":123}]}}`)
			transport := &overflowContinuationTransport{effectiveContinuationTransport: effectiveContinuationTransport{read: raw, resume: raw}, events: make(chan InboundMessage, 1)}
			transport.events <- InboundMessage{Method: "turn/completed", Params: json.RawMessage(`{"threadId":"old-thread","turn":{"id":"new-turn","status":"completed"}}`)}
			close(transport.events)
			var before, observed bool
			control := &seam.ContinuationControl{Decision: decision,
				Authorize: func(ctx context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
					next := ev
					next.Remote = &remote
					return continuationpolicy.Decide(ctx, next)
				},
				BeforeTurn: func(_ context.Context, d seam.ContinuationDecision, session seam.ProviderSession) error {
					before = d.SourceReceipt == "failed-receipt" && d.SourceHead == "failed-head" && d.SourceGeneration == 2 && session.ProviderSessionID == "old-thread"
					return nil
				},
				ObserveTurn: func(_ context.Context, session seam.ProviderSession) error {
					observed = session.ProviderSessionID == "old-thread" && session.ProviderTurnID == "new-turn"
					return nil
				},
			}
			req := seam.DispatchRequest{PermissionTier: testFullTier, Binding: ev.Binding, Credential: ev.Credential, History: ev.History,
				Continuation: control, Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "next-operation"}, Input: seam.TextContent("continue now")}}
			a := New("binding-1", transport, hostTestLogger())
			out, err := a.dispatch(context.Background(), req, &hostTestSink{}, transport, true)
			if err != nil || out.Failure != nil || out.TerminalEventType != seam.StreamMessageCompleted || !before || !observed {
				t.Fatalf("out=%+v err=%v before=%v observed=%v", out, err, before, observed)
			}
			starts, resumes := 0, 0
			for i, method := range transport.methods {
				if method == methodThreadStart {
					t.Fatal("overflow silently imported a fresh thread")
				}
				if method == methodThreadResume {
					resumes++
				}
				if method == methodTurnStart {
					starts++
					params := transport.params[i].(turnStartParams)
					raw, _ := json.Marshal(params)
					if params.ThreadID != "old-thread" || strings.Contains(string(raw), "do not import") || !strings.Contains(string(raw), "continue now") {
						t.Fatalf("next turn input=%s", raw)
					}
				}
			}
			if starts != 1 || resumes != 1 {
				t.Fatalf("methods=%v", transport.methods)
			}
			t.Logf("mode=%s receipt=failed-receipt head=failed-head generation=2 thread=old-thread new_turn=new-turn methods=%v; only new input sent", mode, transport.methods)
		})
	}
}

// A changed account, home or sign-in source leaves the thread, as does Codex
// answering for another thread. A model change, the earlier turn's outcome,
// an unsettled attempt, a refreshed sign-in of the same account or the
// thread's latest turn never does: Codex takes the model per turn and
// continues its own thread after any of them.
func TestOverflowContinuationKeepsThreadUnlessSelectionChanges(t *testing.T) {
	imports := map[string]bool{"account": true, "home": true, "credential": true, "credential_source": true, "remote_thread": true}
	for _, change := range []string{"account", "home", "credential", "credential_generation", "credential_source", "model", "generic_failure", "pending", "remote_turn", "remote_thread", "remote_status", "remote_timestamp", "remote_not_loaded"} {
		t.Run(change, func(t *testing.T) {
			ev := overflowContinuationEvidence(t)
			d, failure := continuationpolicy.Decide(context.Background(), ev)
			if failure != nil {
				t.Fatal(failure)
			}
			switch change {
			case "account":
				ev.Binding.AccountID = "other"
			case "home":
				ev.NativeHome, _ = seam.NewCodexAccountHomeAffinity("other")
			case "credential":
				ref := seam.CredentialReferenceID("other")
				ev.History.Continuation.Receipt.CredentialReferenceID = &ref
			case "model":
				ev.Binding.VendorModelID = "other"
			case "credential_generation":
				generation := int64(2)
				ev.History.Continuation.Receipt.CredentialGeneration = &generation
			case "credential_source":
				ev.History.Continuation.Receipt.Continuation.CredentialSource = "other-source"
			case "generic_failure":
				ev.History.Continuation.Receipt.Error = nil
			case "pending":
				ev.History.Continuation.Pending = []seam.OpaqueID{"unsettled"}
			default:
				completed := int64(123)
				ev.Decision = &d
				ev.Remote = &seam.RemoteContinuation{ThreadID: "old-thread", TurnID: "failed-turn", TurnStatus: "failed", TurnCompletedAt: &completed, ThreadStatus: "idle", Complete: true}
				switch change {
				case "remote_turn":
					ev.Remote.TurnID = "other"
				case "remote_thread":
					ev.Remote.ThreadID = "other"
				case "remote_status":
					ev.Remote.TurnStatus = "completed"
				case "remote_timestamp":
					ev.Remote.TurnCompletedAt = nil
				case "remote_not_loaded":
					ev.Remote.ThreadStatus = "notLoaded"
				}
			}
			got, failure := continuationpolicy.Decide(context.Background(), ev)
			resumed := failure == nil && got.Mode == seam.ContinuationResume && got.Session != nil && got.Session.ProviderSessionID == "old-thread"
			if imports[change] == resumed {
				t.Fatalf("changed %s: resumed=%v want %v decision=%+v failure=%v", change, resumed, !imports[change], got, failure)
			}
		})
	}
}
