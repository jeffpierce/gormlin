package dag

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type noStandingAgents struct{}

func (noStandingAgents) ReadStandingAgent(context.Context, seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return nil, nil
}
func (noStandingAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

// goalHoldFixture is a Jobs run of independent tasks under a goal, on real conversation, goal and
// Jobs stores in a temp root.
type goalHoldFixture struct {
	t        *testing.T
	ctx      context.Context
	logs     *bytes.Buffer
	s        *Store
	goals    *goals.Store
	run      *runDoc
	endpoint seam.SurfaceEndpoint
	parent   seam.ConversationCoordinate
	goal     seam.GoalReceipt
	producer *conversation.WorkProducer
	open     func() (*Store, *goals.Store)
}

func newGoalHoldFixture(t *testing.T, taskIDs ...seam.OpaqueID) *goalHoldFixture {
	t.Helper()
	ctx, root := context.Background(), t.TempDir()
	f := &goalHoldFixture{t: t, ctx: ctx, logs: &bytes.Buffer{}}
	log := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homestest.Open(t, root, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	desc, _ := providerconfig.DefaultRegistry().Lookup(providerconfig.RouteTypeAnthropicAPIMessages)
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &config.ProviderState{RouteGenerations: map[string]int{"route": 4}, Desired: providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion,
		Vendors:      []providerconfig.Vendor{{ID: desc.VendorID, Label: "fixture", Enabled: true}},
		Accounts:     []providerconfig.Account{{ID: "account", VendorID: desc.VendorID, Label: "fixture", Enabled: true}},
		BillingLanes: []providerconfig.BillingLane{{ID: "payer", IntendedClass: desc.IntendedBillingClass}},
		Credentials:  []providerconfig.CredentialReference{{ID: "credential", AccountID: "account", SourceID: "source", Enabled: true, Uses: []providerconfig.CredentialUse{{RouteID: "route", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, ExpectedCredentialClass: desc.CredentialClass}}}},
		Routes:       []providerconfig.Route{{ID: "route", AccountID: "account", TypeID: desc.ID, CredentialID: "credential", BillingLaneID: "payer", Modes: []seam.ExecutionMode{seam.ExecutionModeOrdinary}, Enabled: true}}}}
	authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	authority.SetStandingAgentEntries(noStandingAgents{})
	f.endpoint = seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	openConversations := func() *conversation.Store {
		c := conversation.NewStore(h, slog.New(slog.DiscardHandler))
		if err := c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
			t.Fatal(err)
		}
		c.SetStandingAgentAuthority(authority)
		c.SetCurrentEndpoint(f.endpoint)
		return c
	}
	conversations := openConversations()
	parent, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	f.parent = parent.Conversation
	f.goals = goals.NewStore(h, nil, slog.New(slog.DiscardHandler))
	spec := seam.GoalSpec{Objective: "phase 2", Target: seam.GoalTarget{StandingAgentID: f.parent.StandingAgentID, Original: f.parent}}
	if f.goal, err = f.goals.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, f.operator()); err != nil {
		t.Fatal(err)
	}
	f.open = func() (*Store, *goals.Store) {
		g := f.goals
		s, err := NewStore(StoreConfig{Homes: h, Conversations: conversations, Configuration: authority, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		s.SetGoalStateReader(g)
		return s, g
	}
	f.s, _ = f.open()
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(desc.ID), RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: authority.Current().Revision, BillingLaneID: "payer",
		VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC()}
	f.run = &runDoc{RunID: seam.NewOpaqueID(), Principal: string(f.endpoint.PrincipalID), Parent: f.parent, ParentBinding: dagSelection{RouteModel: choice},
		State: "pending", CreatedAt: now(), CallerOperationID: "caller-op", CallerToolCallID: "tool-call", GoalID: f.goal.GoalID, GoalRevision: f.goal.Revision}
	for _, id := range taskIDs {
		f.run.Tasks = append(f.run.Tasks, &taskDoc{ID: id, State: "ready", Spec: seam.DAGTaskSpec{Title: string(id), StandingAgentID: seam.StandingAgentID, Instructions: "sleep"}, Binding: dagSelection{RouteModel: choice}})
	}
	if err = f.s.insert(f.run); err != nil {
		t.Fatal(err)
	}
	if f.producer, _, err = f.s.OpenWorkProducer(ctx, ctx, f.run.RunID); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *goalHoldFixture) operator() seam.GoalCommandContext {
	return seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: f.endpoint.PrincipalID, DirectHumanRequest: true}
}

// control applies a goal action to the fixture's goal and returns the new receipt.
func (f *goalHoldFixture) control(action seam.GoalAction, command string, blocker *seam.GoalBlocker) seam.GoalReceipt {
	f.t.Helper()
	cmd := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(command), Action: action, GoalID: f.goal.GoalID, GoalRevision: f.goal.Revision, Blocker: blocker}
	caller := f.operator()
	if action == seam.GoalBlockAction {
		caller = seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: f.endpoint.PrincipalID, SourceOperationID: "caller-op"}
	}
	receipt, err := f.goals.ApplyGoal(f.ctx, cmd, caller)
	if err != nil {
		f.t.Fatalf("%s: %v", action, err)
	}
	f.goal = receipt
	return receipt
}

// admit admits the task's first attempt, as the executor does.
func (f *goalHoldFixture) admit(task seam.OpaqueID) seam.DAGAttemptSnapshot {
	f.t.Helper()
	attempt, err := f.s.admitTask(f.ctx, f.producer, f.run.RunID, task, false)
	if err != nil {
		f.t.Fatalf("admit %s: %v", task, err)
	}
	return attempt
}

// capture is the worker's first request asking for its goal attribution, as dispatch does.
func (f *goalHoldFixture) capture(task seam.OpaqueID, attempt seam.DAGAttemptSnapshot) (seam.GoalExecutionCaptureReply, error) {
	source := seam.DAGGoalSource{RunID: f.run.RunID, TaskID: task, AttemptID: attempt.AttemptID, WorkOriginID: attempt.WorkOriginID, OperationID: "worker-" + attempt.AttemptID,
		PrincipalID: f.endpoint.PrincipalID, CallerOperationID: "caller-op", CallerToolCallID: "tool-call", ParentConversationID: f.parent.ConversationID,
		ParentStandingAgentID: f.parent.StandingAgentID, RunGoalID: f.goal.GoalID, RunGoalRevision: f.goal.Revision}
	return f.goals.CaptureGoalExecution(f.ctx, seam.GoalExecutionCapture{OperationID: "worker-" + attempt.AttemptID, PrincipalID: f.endpoint.PrincipalID,
		StandingAgentID: seam.StandingAgentID, ConversationID: attempt.Child.ConversationID, WorkRole: "delegated", DAGSource: &source})
}

// hold records the held result the worker's dispatch records when its goal refused it.
func (f *goalHoldFixture) hold(task seam.OpaqueID, attempt seam.DAGAttemptSnapshot, refusal error) {
	f.t.Helper()
	goalID, state, held := seam.GoalNotActiveOf(refusal)
	if !held {
		f.t.Fatalf("goal did not refuse the worker as not active: %v", refusal)
	}
	hold := seam.GoalNotActiveHold(goalID, state)
	result := seam.ChildResultObservation{ResultID: "held-" + attempt.AttemptID, ReceiptID: "receipt-" + attempt.AttemptID, Outcome: seam.OutcomeHeld, Error: &hold,
		Source: seam.ChildResultSource{Kind: "provider_result"}, SourceObservedAt: time.Now().UTC()}
	if err := f.s.mutate(f.run.RunID, func(r *runDoc) error {
		f.s.applyObserved(r, observed{task: task, attempt: attempt.AttemptID, observations: []seam.ChildResultObservation{result}, latest: result})
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// task reads the task's state, reason, attempt count and current attempt.
func (f *goalHoldFixture) task(id seam.OpaqueID) (state, reason string, attempts int, current seam.OpaqueID) {
	f.t.Helper()
	if err := f.s.read(f.run.RunID, func(r *runDoc) error {
		t := r.task(id)
		state, reason, attempts, current = t.State, t.Reason, len(t.Attempts), t.Current
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	return
}
