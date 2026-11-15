package message

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobResultCredentialReferenceAtAdmission(t *testing.T) {
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	var revision atomic.Uint64
	revision.Store(169)
	store := newFakeStore()
	store.seed(seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1, StandingAgentID: seam.StandingAgentID})
	adapter := &fakeAdapter{bindingID: testBindingID}
	activateUsageBinding(t, runtime, 0, 169, 1, "payer-a", adapter)
	a := runtimeMessageAuthority(t, &revision, runtime, store, adapter)
	cmd := newTestCommand("conversation", "head", 1)
	cmd.ExpectedCredentialReference = "different-credential"
	accepted, err := a.Send(context.Background(), cmd, &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceRejected || accepted.Error == nil || accepted.Error.UnderlyingCause.Type != "job_result_credential_changed" || adapter.callCount() != 0 {
		t.Fatalf("different reference reached acceptance/effect: accepted=%+v err=%v calls=%d", accepted, err, adapter.callCount())
	}
	for _, generation := range []int64{1, 2} {
		if failure := expectedJobCredentialFailure("credential", providerSnapshot{credential: fakeHandle{ref: "credential", gen: generation}}); failure != nil {
			t.Fatalf("same reference generation %d refused: %v", generation, failure)
		}
	}
	if expectedJobCredentialFailure("credential", providerSnapshot{}) == nil {
		t.Fatal("unavailable credential accepted")
	}
}

func TestJobResultCredentialClearedOnlyForSavedChoice(t *testing.T) {
	choice := inboxSelectionFixture("current")
	cmd := seam.SendCommand{ModelBindingID: "legacy", ExpectedCredentialReference: "credential"}
	selectInboxModelChoice(&cmd, seam.ConversationModelChoice{Source: "global_default", RouteModel: &choice})
	if cmd.ExpectedCredentialReference != "credential" {
		t.Fatal("derived choice replaced original job credential")
	}
	selectInboxModelChoice(&cmd, seam.ConversationModelChoice{Source: "saved", RouteModel: &choice})
	if cmd.ExpectedCredentialReference != "" || cmd.RouteModel == nil {
		t.Fatal("saved current choice did not replace original job credential")
	}
}
