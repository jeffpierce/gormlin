package dag

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/message"
	outcomeclassifier "github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func TestDAGWorkerFirstDispatchKeepsOperatorGrant(t *testing.T) {
	f := newRetryFixture(t)
	store := f.s.conversations
	snapshot := f.auth.Current()
	revision := seam.ConfigRevisionInt(int64(snapshot.Revision))
	settings := config.GeneralSettingsForSnapshot(snapshot.Config)
	tier := seam.ResolvedPermissionTier{Tier: seam.PermissionTierPlan, ConfigRevision: revision}
	grant := &seam.OperatorGrantSnapshot{
		PrincipalID: f.endpoint.PrincipalID, ConversationID: f.parent.ConversationID,
		StandingAgentID: f.parent.StandingAgentID, PermissionTier: tier, PermissionCeiling: tier.Tier,
	}
	if err := f.s.mutate(f.run, func(run *runDoc) error {
		run.OperatorGrant = grant.Clone()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if count, err := f.s.Advance(f.ctx, f.run, 1); err != nil || count != 1 {
		t.Fatalf("DAG advance admitted %d tasks: %v", count, err)
	}
	run, err := f.state()
	if err != nil {
		t.Fatal(err)
	}
	task := run.task("task")
	_, attempt := run.attempt(task.Current)
	if attempt == nil || attempt.Admission == nil || attempt.Admission.RouteModel == nil {
		t.Fatal("DAG attempt did not retain the child and its route")
	}
	child := attempt.Admission
	retained, delegated, err := store.ReadDelegatedConversationGrant(f.ctx, child.Child.ConversationID)
	rootMatches := delegated && reflect.DeepEqual(retained, run.OperatorGrant)
	t.Logf("child root %s: delegated=%t grant_present=%t matches_run=%t", child.Child.ConversationID, delegated, retained != nil, rootMatches)
	if err != nil {
		t.Fatalf("read child grant: %v", err)
	}

	producer := f.producer()
	command, err := store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{
		WorkOriginID: child.WorkOriginID, ProducerRevision: child.ProducerRevision,
		Target: child.Child, ExpectedConfigRevision: child.ConfigRevision,
	})
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := store.NewWorkDispatch(producer, f.endpoint, command)
	if err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.DiscardHandler)
	choice := *child.RouteModel
	metadata, err := config.RouteModelMetadata(snapshot.Config, choice.RouteModelIntent)
	if err != nil {
		t.Fatal(err)
	}
	adapter := dagGrantAdapter{calls: make(chan seam.OpaqueID, 1)}
	runtime := newDAGGrantProvider(t, f.ctx, choice, adapter)
	authority := message.New(message.Config{
		Store: store, Journal: store, Runtime: runtime, UsageStore: usage.NewStore(f.h, log),
		Logger: log, Classifier: dagGrantClassifier{},
		ReadAdmissionConfig: func(context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			return revision, settings, nil
		},
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return choice, metadata, nil
		},
		CaptureOperatorGrant: func(context.Context, seam.OperatorGrantSnapshot) (*seam.OperatorGrantSnapshot, error) {
			return nil, errors.New("delegated dispatch must use the saved grant")
		},
		CheckOperatorGrant: func(context.Context, *seam.OperatorGrantSnapshot) error { return nil },
	})
	t.Cleanup(authority.Close)

	sink := dagGrantSink{results: make(chan seam.Result, 1)}
	sent, err := authority.SendWork(f.ctx, dispatch, sink)
	if err != nil {
		t.Fatalf("first child dispatch: %v", err)
	}
	if sent.Accepted.Error != nil {
		t.Fatalf("first child dispatch: state=%s code=%s cause=%s", sent.Accepted.State,
			sent.Accepted.Error.Code, sent.Accepted.Error.UnderlyingCause.Type)
	}
	if sent.Accepted.State != seam.AcceptanceAccepted || sent.Accepted.ConversationID != child.Child.ConversationID {
		t.Fatalf("first child dispatch did not accept the enrolled child: %+v", sent.Accepted)
	}
	select {
	case result := <-sink.results:
		if result.OperationID != sent.Accepted.OperationID || result.Outcome != seam.OutcomeCompleted {
			t.Fatalf("first child dispatch did not complete: outcome=%s error=%+v", result.Outcome, result.Error)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first child dispatch did not settle")
	}
	select {
	case id := <-adapter.calls:
		if id != child.Child.ConversationID {
			t.Fatalf("provider got conversation %s, want %s", id, child.Child.ConversationID)
		}
	default:
		t.Fatal("accepted dispatch did not reach the provider")
	}
	t.Logf("first child dispatch: state=%s operation=%s provider=called outcome=completed", sent.Accepted.State, sent.Accepted.OperationID)
	if !rootMatches {
		t.Fatal("child root grant differs from the retained run grant")
	}
}

func newDAGGrantProvider(t *testing.T, ctx context.Context, choice seam.RouteModelCoordinate, adapter seam.ProviderAdapter) *providerruntime.Registry {
	t.Helper()
	runtime := providerruntime.New(providerruntime.Options{})
	t.Cleanup(runtime.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: choice.RouteInstanceID, Generation: choice.RouteGeneration}
	route := providerruntime.RouteResource{
		Key: key, AccountID: choice.AccountID, RouteType: choice.RouteTypeID,
		CredentialReference: choice.CredentialReference, CredentialGeneration: choice.CredentialGeneration,
		Credential:      dagGrantCredential{ref: choice.CredentialReference, generation: choice.CredentialGeneration},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return adapter, nil },
	}
	owner := providerruntime.ResourceOwner{Key: key, Close: func(context.Context) error { return nil }}
	candidate, err := runtime.PrepareRoutes(choice.ConfigurationRevision, nil, []providerruntime.RouteResource{route}, []providerruntime.ResourceOwner{owner})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runtime.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	return runtime
}

type dagGrantCredential struct {
	ref        seam.CredentialReferenceID
	generation int64
}

func (c dagGrantCredential) ReferenceID() seam.CredentialReferenceID { return c.ref }
func (c dagGrantCredential) Generation() int64                       { return c.generation }
func (dagGrantCredential) AuthClass() seam.AuthClass                 { return seam.AuthClassAPIKey }

type dagGrantAdapter struct{ calls chan seam.OpaqueID }

func (dagGrantAdapter) BindingID() seam.OpaqueID { return "" }
func (a dagGrantAdapter) Dispatch(_ context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	a.calls <- req.Command.ConversationID
	err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, err
}

type dagGrantSink struct{ results chan seam.Result }

func (dagGrantSink) Emit(seam.StreamEvent) error       { return nil }
func (dagGrantSink) Accepted(seam.Accepted) error      { return nil }
func (dagGrantSink) Error(seam.ErrorEvent) error       { return nil }
func (s dagGrantSink) Result(result seam.Result) error { s.results <- result; return nil }

type dagGrantClassifier struct{}

func (dagGrantClassifier) Classify(ctx context.Context, evidence seam.ClassificationEvidence) seam.TypedError {
	return outcomeclassifier.Classify(ctx, evidence)
}
