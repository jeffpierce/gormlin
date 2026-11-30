package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// replayPermit is a work dispatch capability whose conversation store
// answers each step the way the test names: begin returns a saved acceptance
// (a same-command replay) or refuses with a typed error, which the authority
// records through decide; decide returns a saved refusal, a decision another
// operation saved, or records this one.
type replayPermit struct {
	command seam.SendCommand
	begin   func(seam.Accepted) (*seam.Accepted, error)
	decide  func(seam.Accepted) (*seam.WorkAdmissionDecision, *seam.Accepted)
	replay  *seam.Accepted
	// savesPending: Prepare finished saving the replayed decision, which an
	// earlier call left pending, as conversation/work_decision_pending.go does.
	savesPending bool
}

func (*replayPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (p *replayPermit) Prepare(ctx context.Context) (seam.SendCommand, *seam.Accepted, error) {
	if p.replay != nil && p.savesPending {
		seam.NoteWorkDecisionSaved(ctx, seam.WorkAdmissionDecision{DecisionID: "decision-left-pending", Observation: *p.replay})
	}
	if p.replay != nil {
		return seam.SendCommand{}, p.replay, nil
	}
	return p.command, nil, nil
}
func (p *replayPermit) BeginWorkDispatch(_ context.Context, _ seam.SendCommand, accepted seam.Accepted) (*seam.Accepted, error) {
	return p.begin(accepted)
}
func (p *replayPermit) RecordWorkDecision(_ context.Context, _ seam.SendCommand, accepted seam.Accepted, _ seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	decision, existing := p.decide(accepted)
	return decision, existing, nil
}

func replayTestAuthority(t *testing.T) (*Authority, seam.SendCommand) {
	t.Helper()
	ctx := context.Background()
	conversationID, headID := seam.NewOpaqueID(), seam.NewOpaqueID()
	store := &pendingWorkTestStore{newFakeStore()}
	store.seed(seam.Conversation{ConversationID: conversationID, HeadID: headID, Generation: 1, StandingAgentID: seam.StandingAgentID})
	choice := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 4, CredentialReference: "credential", CredentialGeneration: 5, ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "synthetic-model", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	adapter := &fakeAdapter{}
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	candidate, err := runtime.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key, AccountID: choice.AccountID, RouteType: choice.RouteTypeID, CredentialReference: choice.CredentialReference, CredentialGeneration: 5, Credential: fakeHandle{ref: choice.CredentialReference, gen: 5}, AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil }}}, []providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	a := New(Config{Runtime: runtime, Store: store, Journal: &boundedFrameJournal{}, UsageStore: pendingWorkUsage{}, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1), ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return choice, seam.UsageBindingMetadata{BillingLaneID: "payer"}, nil
	}})
	t.Cleanup(a.Close)
	cmd := newTestCommand(conversationID, headID, 1)
	cmd.ModelBindingID, cmd.RouteModel = "", &choice.RouteModelIntent
	cmd.Origin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: "origin", OriginOperationID: "parent"}}
	return a, cmd
}

// SendWork says Replayed exactly when the conversation store answered with a
// decision it had already saved: a prepared replay, a same-command admission
// replay, a same-command refusal replay, or a refusal another operation
// saved first. A refusal this send saved is not, and a prepared decision this
// send finished saving from pending says SavedPendingDecision instead.
func TestSendWorkSaysWhenTheAnswerIsAReplay(t *testing.T) {
	saved := func(state seam.AcceptanceState) *seam.Accepted {
		out := seam.Accepted{Envelope: seam.Envelope{OperationID: "op-saved-earlier"}, State: state}
		if state == seam.AcceptanceRejected {
			out.Error = &seam.TypedError{Code: seam.CodeGenerationStale}
		}
		return &out
	}
	refuse := func(seam.Accepted) (*seam.Accepted, error) {
		return nil, seam.TypedError{Code: seam.CodeGenerationStale, Message: "synthetic admission refusal"}
	}
	for _, tc := range []struct {
		name         string
		permit       func(seam.SendCommand) *replayPermit
		state        seam.AcceptanceState
		replayed     bool
		savedPending bool
	}{
		{"prepared replay", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, replay: saved(seam.AcceptanceRejected)}
		}, seam.AcceptanceRejected, true, false},
		{"prepared decision this send saved from pending", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, replay: saved(seam.AcceptanceRejected), savesPending: true}
		}, seam.AcceptanceRejected, false, true},
		{"same-command admission replay", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, begin: func(seam.Accepted) (*seam.Accepted, error) { return saved(seam.AcceptanceAccepted), nil }}
		}, seam.AcceptanceAccepted, true, false},
		{"same-command refusal replay", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, begin: refuse, decide: func(seam.Accepted) (*seam.WorkAdmissionDecision, *seam.Accepted) {
				return nil, saved(seam.AcceptanceRejected)
			}}
		}, seam.AcceptanceRejected, true, false},
		{"refusal another operation saved", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, begin: refuse, decide: func(seam.Accepted) (*seam.WorkAdmissionDecision, *seam.Accepted) {
				return &seam.WorkAdmissionDecision{Observation: *saved(seam.AcceptanceRejected)}, nil
			}}
		}, seam.AcceptanceRejected, true, false},
		{"refusal saved by this send", func(cmd seam.SendCommand) *replayPermit {
			return &replayPermit{command: cmd, begin: refuse, decide: func(accepted seam.Accepted) (*seam.WorkAdmissionDecision, *seam.Accepted) {
				return &seam.WorkAdmissionDecision{Observation: accepted}, nil
			}}
		}, seam.AcceptanceRejected, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, cmd := replayTestAuthority(t)
			got, err := a.SendWork(context.Background(), tc.permit(cmd), &fakeSink{})
			if err != nil {
				t.Fatalf("SendWork: %v", err)
			}
			t.Logf("state=%s operation=%s replayed=%v saved_pending=%v", got.Accepted.State, got.Accepted.OperationID, got.Replayed, got.SavedPendingDecision)
			if got.Accepted.State != tc.state || got.Replayed != tc.replayed || got.SavedPendingDecision != tc.savedPending {
				t.Fatalf("got state=%s replayed=%v saved_pending=%v, want state=%s replayed=%v saved_pending=%v",
					got.Accepted.State, got.Replayed, got.SavedPendingDecision, tc.state, tc.replayed, tc.savedPending)
			}
		})
	}
}
