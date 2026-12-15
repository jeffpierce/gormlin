package message

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalAdmissionRig is the message authority wired to the real goal store and
// runtime and to one stub provider route. Every turn it runs goes through
// request admission (admitProviderBoundary, then the goal usage write) and
// the stub reports each request's usage the way a provider does, so the
// parent goal's request count, tokens and spend are what the host would
// count. Children and Jobs workers enter through SendWork, as the spawn tool
// and the Jobs runner do.
type goalAdmissionRig struct {
	t        *testing.T
	ctx      context.Context
	root     string
	a        *Authority
	goals    *goalruntime.Runtime
	store    *goalAdmissionStore
	usage    *goalAdmissionUsage
	jobs     goalAdmissionJobs
	goalJobs *jobfiles.Store
	choice   seam.RouteModelCoordinate
	adapter  *fakeAdapter
	terminal chan seam.OpaqueID
	goal     seam.GoalReceipt
	endpoint seam.AttachmentCoordinate
	heads    map[seam.OpaqueID]seam.OpaqueID
	// next is the usage the stub provider reports for its next request.
	mu   sync.Mutex
	next []goalAdmissionReport
}

// goalAdmissionReport is what the stub provider reports for one request.
type goalAdmissionReport struct{ input, output int64 }

// goalAdmissionCents is a request's estimated price: one cent per hundred tokens.
func goalAdmissionCents(tokens int64) int { return int(tokens / 100) }

func newGoalAdmissionRig(t *testing.T, budgets []seam.GoalBudget) *goalAdmissionRig {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &goalAdmissionRig{t: t, ctx: ctx, root: root, goals: goalruntime.New(goals.NewStore(h, sameTarget{}, nil), nil),
		store: &goalAdmissionStore{pendingWorkTestStore: &pendingWorkTestStore{newFakeStore()}, items: map[seam.OpaqueID][]seam.InboxItem{}},
		usage: &goalAdmissionUsage{views: map[seam.OpaqueID]*seam.UsageAttemptView{}},
		jobs:  goalAdmissionJobs{mu: &sync.Mutex{}, callers: map[seam.OpaqueID]seam.DAGGoalSource{}}, terminal: make(chan seam.OpaqueID, 16), heads: map[seam.OpaqueID]seam.OpaqueID{}}
	r.goalJobs = h.Jobs
	r.goals.SetUsageReader(r.usage)
	r.goals.SetValuator(r.usage)
	r.choice = seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 4,
		CredentialReference: "credential", CredentialGeneration: 5, ConfigurationRevision: 1, BillingLaneID: "payer", VendorModelID: "synthetic-model", ExecutionMode: seam.ExecutionModeOrdinary},
		ObservationProvenance: seam.RouteModelObservationUnavailable}
	r.adapter = &fakeAdapter{behavior: r.provide}
	providers := providerruntime.New(providerruntime.Options{})
	t.Cleanup(providers.Close)
	key := providerruntime.ResourceKey{RouteInstanceID: r.choice.RouteInstanceID, Generation: r.choice.RouteGeneration}
	candidate, err := providers.PrepareRoutes(1, nil, []providerruntime.RouteResource{{Key: key, AccountID: r.choice.AccountID, RouteType: r.choice.RouteTypeID,
		CredentialReference: r.choice.CredentialReference, CredentialGeneration: 5, Credential: fakeHandle{ref: r.choice.CredentialReference, gen: 5},
		AdapterForModel: func(seam.BindingCoordinate) (seam.ProviderAdapter, error) { return r.adapter, nil }}},
		[]providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = providers.Activate(ctx, 0, candidate, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	}); err != nil {
		t.Fatal(err)
	}
	metadata := seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: providerconfig.BillingMeteredAPI}
	r.a = New(Config{Runtime: providers, Store: r.store, Journal: &boundedFrameJournal{}, UsageStore: r.usage, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return r.choice, metadata, nil
		},
		GoalExecutions: r.goals, GoalContinuations: r.goals, GoalUsage: r.goals, DAGGoalSources: r.jobs,
		OnTerminal: func(op seam.OpaqueID) { r.terminal <- op }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(r.a.Close)
	r.endpoint.Endpoint = seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "p1"}
	r.endpoint.AttachmentID, r.endpoint.AttachmentRevision = "attachment", 1
	for conversation, agent := range map[seam.OpaqueID]seam.OpaqueID{"goal-conversation": "lead", "child-conversation": "helper", "worker-conversation": "lead",
		"grandchild-conversation": "helper", "other-conversation": "lead"} {
		head := seam.NewOpaqueID()
		r.heads[conversation] = head
		r.store.seed(seam.Conversation{ConversationID: conversation, HeadID: head, Generation: 1, StandingAgentID: agent})
	}
	r.goal = r.createGoal("goal-conversation", "lead", budgets)
	return r
}

// createGoal sets a goal for an agent's conversation, as the person does.
func (r *goalAdmissionRig) createGoal(conversation, agent seam.OpaqueID, budgets []seam.GoalBudget) seam.GoalReceipt {
	r.t.Helper()
	coord := seam.ConversationCoordinate{ConversationID: conversation, StandingAgentID: agent, HeadID: r.heads[conversation]}
	spec := seam.GoalSpec{Objective: "ship the pilot from " + string(conversation), Target: seam.GoalTarget{StandingAgentID: agent, Original: coord}, Budgets: budgets}
	created, err := r.goals.ApplyGoal(r.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-" + conversation, Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		r.t.Fatal(err)
	}
	return created
}

// provide is the stub provider: it reports the queued usage for this request
// through the request's own usage observer, as an adapter does, and completes.
func (r *goalAdmissionRig) provide(ctx context.Context, req seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
	r.mu.Lock()
	report := goalAdmissionReport{input: 1000, output: 100}
	if len(r.next) > 0 {
		report, r.next = r.next[0], r.next[1:]
	}
	r.mu.Unlock()
	if req.UsageObserver == nil {
		return seam.DispatchOutcome{}, fmt.Errorf("the request carries no usage observer")
	}
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	total := report.input + report.output
	input, output := report.input, report.output
	if err := req.UsageObserver.Observe(ctx, seam.UsageObservation{Source: "provider", SourceKey: "stub", Scope: "request", Complete: true, ObservedAt: time.Now().UTC(),
		EvidenceClass: "provider_reported", Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, TotalTokens: &total}}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted}, nil
}

// report queues what the stub provider reports for the next request.
func (r *goalAdmissionRig) report(input, output int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next = append(r.next, goalAdmissionReport{input: input, output: output})
}

func (r *goalAdmissionRig) command(conversation, agent seam.OpaqueID, origin *seam.AcceptedOrigin) seam.SendCommand {
	cmd := newTestCommand(conversation, r.heads[conversation], 1)
	cmd.StandingAgentID, cmd.ModelBindingID, cmd.RouteModel = agent, "", &r.choice.RouteModelIntent
	cmd.Origin = origin
	return cmd
}

// turn sends one turn from the person in a conversation and waits for it to end.
func (r *goalAdmissionRig) turn(conversation, agent seam.OpaqueID) seam.OpaqueID {
	r.t.Helper()
	origin := &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: r.endpoint}
	origin.ConversationID = conversation
	accepted, err := r.a.Send(r.ctx, r.command(conversation, agent, origin), &fakeSink{})
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		r.t.Fatalf("turn in %s: %v %+v", conversation, err, accepted)
	}
	r.waitTerminal(accepted.OperationID)
	return accepted.OperationID
}

// work sends one child or Jobs worker turn through SendWork and waits for it to end.
func (r *goalAdmissionRig) work(conversation, agent seam.OpaqueID, work *seam.AcceptedWorkOrigin) seam.OpaqueID {
	r.t.Helper()
	origin := &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: r.endpoint, Work: work}
	origin.ConversationID = conversation
	result, err := r.a.SendWork(r.ctx, &goalAdmissionPermit{command: r.command(conversation, agent, origin)}, &fakeSink{})
	if err != nil || result.Accepted.State != seam.AcceptanceAccepted {
		r.t.Fatalf("work in %s: %v %+v", conversation, err, result.Accepted)
	}
	r.waitTerminal(result.Accepted.OperationID)
	return result.Accepted.OperationID
}

func (r *goalAdmissionRig) waitTerminal(op seam.OpaqueID) {
	r.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case done := <-r.terminal:
			if done == op {
				return
			}
		case <-deadline:
			r.t.Fatalf("operation %s did not end", op)
		}
	}
}

// child is a spawned child's work origin: its message producer names the parent operation.
func goalAdmissionChild(parentOp, origin seam.OpaqueID) *seam.AcceptedWorkOrigin {
	return &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: "admission-" + origin, InvocationID: "invocation-" + origin, OriginKind: "child",
		Producer: seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: parentOp}}
}

// spawn links a child's work origin to the operation that spawned it and
// enrolls it, as the spawn tool's admission hooks do.
func (r *goalAdmissionRig) spawn(parentOp, origin seam.OpaqueID) {
	r.t.Helper()
	parent, err := r.goals.GoalExecutionForOperation(r.ctx, parentOp)
	if err != nil || !parent.Selected {
		r.t.Fatalf("parent %s has no goal snapshot: %v %+v", parentOp, err, parent)
	}
	if _, found, err := r.goals.LinkGoalChildOriginToParentOperation(r.ctx, parentOp, origin); err != nil || !found {
		r.t.Fatalf("link %s: %v found=%v", origin, err, found)
	}
	if err = r.goals.ActivateGoalChild(r.ctx, parent.Snapshot, origin, func() error { return nil }); err != nil {
		r.t.Fatalf("enroll %s: %v", origin, err)
	}
}

// jobsWorker records that a Jobs run's worker was submitted by the caller operation.
func (r *goalAdmissionRig) jobsWorker(callerOp, run, origin seam.OpaqueID) *seam.AcceptedWorkOrigin {
	r.jobs.mu.Lock()
	r.jobs.callers[origin] = seam.DAGGoalSource{RunID: run, TaskID: "task-" + run, AttemptID: "task-attempt-" + run, WorkOriginID: origin, PrincipalID: "p1",
		CallerOperationID: callerOp, CallerToolCallID: "call-" + run, ParentConversationID: "goal-conversation", ParentStandingAgentID: "lead"}
	r.jobs.mu.Unlock()
	return &seam.AcceptedWorkOrigin{WorkOriginID: origin, OriginOperationID: "admission-" + origin, OriginKind: "child",
		Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: run}}
}

// accounting is the parent goal's view, with its accounting.
func (r *goalAdmissionRig) accounting() seam.GoalView {
	r.t.Helper()
	return r.view(r.goal.GoalID)
}

// view is a goal's view, with its accounting, as the goal view reads it.
func (r *goalAdmissionRig) view(goalID seam.OpaqueID) seam.GoalView {
	r.t.Helper()
	page, err := r.goals.ReadGoal(r.ctx, seam.GoalReadQuery{GoalID: goalID, PrincipalID: "p1", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].Accounting == nil {
		r.t.Fatalf("read goal: %v", err)
	}
	return page.Goals[0]
}

// expect checks the parent goal's request count, tokens and spend, all with
// complete coverage. Spend is the estimate price of the tokens.
func (r *goalAdmissionRig) expect(step string, requests int, tokens int64) {
	r.t.Helper()
	view := r.accounting()
	got := view.Accounting
	if len(got.Attempts) != requests || got.Counters.TotalTokens == nil || *got.Counters.TotalTokens != tokens || got.Coverage != "complete" || len(got.UnallocatedAttemptIDs) != 0 {
		total := "none"
		if got.Counters.TotalTokens != nil {
			total = fmt.Sprint(*got.Counters.TotalTokens)
		}
		r.t.Fatalf("%s: goal counts %d requests, %s tokens, coverage %s, unallocated %v; want %d requests, %d tokens, complete",
			step, len(got.Attempts), total, got.Coverage, got.UnallocatedAttemptIDs, requests, tokens)
	}
	want := new(big.Rat).SetFrac64(int64(goalAdmissionCents(tokens)), 100)
	for _, spend := range got.Spend {
		if spend.Amount == nil {
			continue
		}
		amount, ok := new(big.Rat).SetString(*spend.Amount)
		if ok && spend.Currency == "USD" && spend.Coverage == "complete" && amount.Cmp(want) == 0 {
			return
		}
	}
	r.t.Fatalf("%s: goal spend %+v, want %s USD complete", step, got.Spend, want.FloatString(2))
}
