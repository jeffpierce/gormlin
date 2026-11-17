package continuationpolicy

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type continuityCredential struct{}

func (continuityCredential) ReferenceID() seam.CredentialReferenceID { return "credential-1" }
func (continuityCredential) Generation() int64                       { return 3 }
func (continuityCredential) AuthClass() seam.AuthClass               { return seam.AuthClassSubscriptionOAuth }
func (continuityCredential) Env() []string                           { return nil }
func (continuityCredential) SourceIdentity() string                  { return "source-1" }
func (continuityCredential) ApplyCodexAuth(context.Context, seam.CodexAuthTarget) error {
	return nil
}

// A stopped or failed Codex turn leaves its thread for the next turn, as in
// Codex itself; only no recorded thread, or Codex refusing the resume, imports.
func TestNextCodexTurnContinuesThreadWhateverTheLastOutcome(t *testing.T) {
	home, err := seam.NewCodexAccountHomeAffinity("account-1")
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.BindingCoordinate{AccountID: "account-1", RouteTypeID: "RT-OPENAI-SUBSCRIPTION-APPSERVER",
		ExecutionMode: seam.ExecutionModeNativeAgent, VendorModelID: "model-1"}
	ref, generation := seam.CredentialReferenceID("credential-1"), int64(2)
	evidence := func(outcome seam.Outcome, recorded bool) seam.ContinuationEvidence {
		snapshot := &seam.ContinuationSnapshot{}
		if recorded {
			snapshot.Receipt = &seam.Receipt{ReceiptID: "receipt-1", Outcome: outcome, ActualBinding: &binding, NativeHome: home,
				CredentialReferenceID: &ref, CredentialGeneration: &generation,
				ProviderSession: &seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"},
				Continuation:    &seam.ContinuationDecision{NativeHome: home, CredentialSource: "source-1"}}
		}
		return seam.ContinuationEvidence{Binding: binding, Credential: continuityCredential{}, NativeHome: home,
			History: seam.Transcript{Conversation: seam.Conversation{ConversationID: "conversation-1", HeadID: "head-2", Generation: 2},
				Entries: []seam.TranscriptEntry{{MessageID: "m-1", Outcome: outcome}}, Continuation: snapshot}}
	}
	for _, tc := range []struct {
		name     string
		outcome  seam.Outcome
		recorded bool
		refused  bool
		reason   string
	}{
		{name: "stopped", outcome: seam.OutcomeCancelled, recorded: true},
		{name: "failed", outcome: seam.OutcomeFailed, recorded: true},
		{name: "interrupted", outcome: seam.OutcomeInterrupted, recorded: true},
		{name: "no_thread_recorded", outcome: seam.OutcomeCancelled, reason: "no_native_thread_recorded_import"},
		{name: "codex_refused_resume", outcome: seam.OutcomeCancelled, recorded: true, refused: true, reason: "codex_refused_resume_import"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := evidence(tc.outcome, tc.recorded)
			d, failure := Decide(context.Background(), ev)
			if failure == nil && tc.refused {
				ev.Decision, ev.Remote = &d, &seam.RemoteContinuation{Failure: RemoteResumeRefused}
				d, failure = Decide(context.Background(), ev)
			}
			if failure != nil {
				t.Fatalf("failure=%+v", failure)
			}
			if tc.reason != "" {
				if d.Mode != seam.ContinuationImport || d.Reason != tc.reason || d.Session != nil {
					t.Fatalf("decision=%+v want import %s", d, tc.reason)
				}
				return
			}
			if d.Mode != seam.ContinuationResume || d.Session == nil || d.Session.ProviderSessionID != "thread-1" || d.SourceReceipt != "receipt-1" {
				t.Fatalf("decision=%+v want resume of thread-1", d)
			}
		})
	}
}
