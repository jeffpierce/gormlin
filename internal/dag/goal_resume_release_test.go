package dag

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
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

// A Jobs worker whose goal is blocked is held, sends nothing, and starts by
// itself once the goal is resumed, also when the resume comes after a restart.
func TestGoalHeldTaskStartsWhenItsGoalIsResumed(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h, err := homes.Open(root, slog.New(slog.DiscardHandler))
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
	defer authority.Close()
	authority.SetStandingAgentEntries(noStandingAgents{})
	openConversations := func() *conversation.Store {
		c := conversation.NewStore(h, slog.New(slog.DiscardHandler))
		if err := c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
			t.Fatal(err)
		}
		c.SetStandingAgentAuthority(authority)
		return c
	}
	conversations := openConversations()
	endpoint := seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()}
	conversations.SetCurrentEndpoint(endpoint)
	parent, err := conversations.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}

	// The goal the run's agent was working under, blocked by its agent.
	goalStore := goals.NewStore(h, nil, slog.New(slog.DiscardHandler))
	spec := seam.GoalSpec{Objective: "phase 2", Target: seam.GoalTarget{StandingAgentID: parent.Conversation.StandingAgentID, Original: parent.Conversation}}
	created, err := goalStore.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := goalStore.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "block", Action: seam.GoalBlockAction, GoalID: created.GoalID,
		GoalRevision: created.Revision, Blocker: &seam.GoalBlocker{Kind: "waiting", Cause: "the agent waits"}},
		seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: endpoint.PrincipalID, SourceOperationID: "caller-op"})
	if err != nil || blocked.State != seam.GoalBlocked {
		t.Fatalf("block: %v %+v", err, blocked)
	}

	openJobs := func(c *conversation.Store, g *goals.Store) *Store {
		s, err := NewStore(StoreConfig{Homes: h, Conversations: c, Configuration: authority, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		s.SetGoalStateReader(g)
		return s
	}
	s := openJobs(conversations, goalStore)
	choice := &seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(desc.ID), RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 7, ConfigurationRevision: authority.Current().Revision, BillingLaneID: "payer",
		VendorModelID: "claude-opus-5-5", ExecutionMode: seam.ExecutionModeOrdinary}, ObservationAt: time.Now().UTC()}
	run := &runDoc{RunID: seam.NewOpaqueID(), Principal: string(endpoint.PrincipalID), Parent: parent.Conversation, ParentBinding: dagSelection{RouteModel: choice},
		State: "pending", CreatedAt: now(), CallerOperationID: "caller-op", CallerToolCallID: "tool-call", GoalID: created.GoalID, GoalRevision: created.Revision,
		Tasks: []*taskDoc{{ID: "task", State: "ready", Spec: seam.DAGTaskSpec{Title: "day", StandingAgentID: seam.StandingAgentID, Instructions: "play a day"}, Binding: dagSelection{RouteModel: choice}}}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	producer, _, err := s.OpenWorkProducer(ctx, ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.admitTask(ctx, producer, run.RunID, "task", false)
	if err != nil {
		t.Fatalf("first admission: %v", err)
	}

	// The worker's first request asks for its goal attribution, as dispatch
	// does; the blocked goal refuses it and dispatch records the hold.
	source := seam.DAGGoalSource{RunID: run.RunID, TaskID: "task", AttemptID: first.AttemptID, WorkOriginID: first.WorkOriginID, OperationID: "worker-op",
		PrincipalID: endpoint.PrincipalID, CallerOperationID: "caller-op", CallerToolCallID: "tool-call", ParentConversationID: parent.Conversation.ConversationID,
		ParentStandingAgentID: parent.Conversation.StandingAgentID, RunGoalID: created.GoalID, RunGoalRevision: created.Revision}
	_, refusal := goalStore.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "worker-op", PrincipalID: endpoint.PrincipalID,
		StandingAgentID: seam.StandingAgentID, ConversationID: first.Child.ConversationID, WorkRole: "delegated", DAGSource: &source})
	goalID, state, held := seam.GoalNotActiveOf(refusal)
	if !held || goalID != created.GoalID || state != seam.GoalBlocked {
		t.Fatalf("blocked goal did not refuse the worker as not active: %v", refusal)
	}
	hold := seam.GoalNotActiveHold(goalID, state)
	result := seam.ChildResultObservation{ResultID: "held-result", ReceiptID: "receipt", Outcome: seam.OutcomeHeld, Error: &hold,
		Source: seam.ChildResultSource{Kind: "provider_result"}, SourceObservedAt: time.Now().UTC()}
	if err = s.mutate(run.RunID, func(r *runDoc) error {
		s.applyObserved(r, observed{task: "task", attempt: first.AttemptID, observations: []seam.ChildResultObservation{result}, latest: result})
		refreshRunState(r)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	attempts := func(s *Store) (string, string, int, seam.OpaqueID) {
		t.Helper()
		var state, reason string
		var count int
		var current seam.OpaqueID
		if err := s.read(run.RunID, func(r *runDoc) error {
			task := r.task("task")
			state, reason, count, current = task.State, task.Reason, len(task.Attempts), task.Current
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return state, reason, count, current
	}
	if state, reason, count, _ := attempts(s); state != "held" || reason != "ERR-POLICY-UNAVAILABLE: goal_not_active" || count != 1 {
		t.Fatalf("held task: %s %q %d", state, reason, count)
	}
	if n, err := s.Advance(ctx, run.RunID, 2); err != nil || n != 0 {
		t.Fatalf("advance while blocked: %d %v", n, err)
	}
	if state, _, count, _ := attempts(s); state != "held" || count != 1 {
		t.Fatalf("a blocked goal's task started: %s %d", state, count)
	}

	// Restart: new owners read the same files; the operator resumes the goal.
	conversations = openConversations()
	conversations.SetCurrentEndpoint(endpoint)
	goalStore = goals.NewStore(h, nil, slog.New(slog.DiscardHandler))
	s = openJobs(conversations, goalStore)
	if _, err = goalStore.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: blocked.Revision},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, DirectHumanRequest: true}); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if n, err := s.Advance(ctx, run.RunID, 2); err != nil || n != 1 {
		t.Fatalf("advance after resume: %d %v", n, err)
	}
	taskState, _, count, current := attempts(s)
	if taskState != "pending" || count != 2 || current == first.AttemptID {
		t.Fatalf("resumed goal's task did not start: %s attempts %d current %s", taskState, count, current)
	}
	if line := logs.String(); !strings.Contains(line, "DAG task started again: its goal is active") || !strings.Contains(line, string(first.AttemptID)) {
		t.Fatalf("release line:\n%s", line)
	}
}
