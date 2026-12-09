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
	a        *Authority
	goals    *goalruntime.Runtime
	store    *goalAdmissionStore
	usage    *goalAdmissionUsage
	jobs     goalAdmissionJobs
	choice   seam.RouteModelCoordinate
	adapter  *fakeAdapter
	terminal chan seam.OpaqueID
	goal     seam.GoalReceipt
	cfg      Config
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
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &goalAdmissionRig{t: t, ctx: ctx, goals: goalruntime.New(goals.NewStore(h, sameTarget{}, nil), nil),
		store: &goalAdmissionStore{pendingWorkTestStore: &pendingWorkTestStore{newFakeStore()}, items: map[seam.OpaqueID][]seam.InboxItem{}},
		usage: &goalAdmissionUsage{views: map[seam.OpaqueID]*seam.UsageAttemptView{}},
		jobs:  goalAdmissionJobs{mu: &sync.Mutex{}, callers: map[seam.OpaqueID]seam.DAGGoalSource{}}, terminal: make(chan seam.OpaqueID, 16), heads: map[seam.OpaqueID]seam.OpaqueID{}}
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
	r.cfg = Config{Runtime: providers, Store: r.store, Journal: &boundedFrameJournal{}, UsageStore: r.usage, Classifier: fakeClassifier{}, ConfigRevision: seam.ConfigRevisionInt(1),
		ReadRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
			return r.choice, metadata, nil
		},
		GoalExecutions: r.goals, GoalContinuations: r.goals, GoalUsage: r.goals, DAGGoalSources: r.jobs,
		OnTerminal: func(op seam.OpaqueID) { r.terminal <- op }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r.a = New(r.cfg)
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

// restart closes the message authority, as the process exiting does, and
// opens a new one over the same stores. What the old one held only in memory
// is gone.
func (r *goalAdmissionRig) restart() {
	r.t.Helper()
	r.a.Close()
	r.a = New(r.cfg)
	r.t.Cleanup(r.a.Close)
}

// countSends counts the requests the stub provider is handed from now on.
func (r *goalAdmissionRig) countSends() func() int {
	var mu sync.Mutex
	n := 0
	inner := r.adapter.behavior
	r.adapter.behavior = func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		mu.Lock()
		n++
		mu.Unlock()
		return inner(ctx, req, sink)
	}
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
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

// goalAdmissionStore is the conversation store with a queued inbox and
// conversation notices, so held and released wakes can be seen.
type goalAdmissionStore struct {
	*pendingWorkTestStore
	seam.InboxStore
	mu       sync.Mutex
	items    map[seam.OpaqueID][]seam.InboxItem
	finished []seam.OpaqueID
	notices  []seam.ConversationNotice
}

func (*goalAdmissionStore) ReserveMessageCommand(ctx context.Context, _ seam.SendCommand) (context.Context, seam.MessageCommandReservation, error) {
	return ctx, &inboxAcceptedTestReservation{}, nil
}

func (s *goalAdmissionStore) queue(item seam.InboxItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[item.ConversationID] = append(s.items[item.ConversationID], item)
}

func (s *goalAdmissionStore) pending(conversation seam.OpaqueID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items[conversation])
}

func (s *goalAdmissionStore) PrepareInboxStart(_ context.Context, conversation seam.OpaqueID) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.items[conversation]...), nil
}

func (s *goalAdmissionStore) BindInboxAttempt(_ context.Context, ids []seam.OpaqueID, _, _ seam.OpaqueID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(ids)
	return nil
}

func (s *goalAdmissionStore) FinishInbox(_ context.Context, ids []seam.OpaqueID, _ seam.OpaqueID, _ seam.InboxState, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finished = append(s.finished, ids...)
	s.dropLocked(ids)
	return nil
}

func (s *goalAdmissionStore) dropLocked(ids []seam.OpaqueID) {
	claimed := map[seam.OpaqueID]bool{}
	for _, id := range ids {
		claimed[id] = true
	}
	for conversation, items := range s.items {
		kept := items[:0]
		for _, item := range items {
			if !claimed[item.ItemID] {
				kept = append(kept, item)
			}
		}
		s.items[conversation] = kept
	}
}

func (s *goalAdmissionStore) ListInbox(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]seam.InboxItem(nil), s.items[coord.ConversationID]...), nil
}

func (s *goalAdmissionStore) RecoverInbox(context.Context, seam.OpaqueID, []seam.OpaqueID) error {
	return nil
}

// RecordConversationNotice keeps each notice with its event, and records one
// event once, as the conversation store does.
func (s *goalAdmissionStore) RecordConversationNotice(_ context.Context, coord seam.AttachmentCoordinate, notice seam.ConversationNotice, eventID seam.OpaqueID) (seam.ConversationNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.notices {
		for _, o := range n.Occurrences {
			if n.ConversationID == coord.ConversationID && o.EventID == eventID {
				return n, nil
			}
		}
	}
	notice.NoticeID, notice.ConversationID = seam.NewOpaqueID(), coord.ConversationID
	notice.Occurrences = []seam.ConversationNoticeOccurrence{{EventID: eventID, ObservedAt: time.Now().UTC()}}
	s.notices = append(s.notices, notice)
	return notice, nil
}

func (s *goalAdmissionStore) ListConversationNotices(_ context.Context, coord seam.AttachmentCoordinate) ([]seam.ConversationNotice, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []seam.ConversationNotice
	for _, n := range s.notices {
		if n.ConversationID == coord.ConversationID {
			out = append(out, n)
		}
	}
	return out, nil
}

// goalAdmissionUsage is the usage store: it keeps each admitted attempt with
// the counters its provider reported, and values it at the estimate price, as
// the pricing store values a captured attempt.
type goalAdmissionUsage struct {
	mu    sync.Mutex
	views map[seam.OpaqueID]*seam.UsageAttemptView
}

func (u *goalAdmissionUsage) BeginAttempt(_ context.Context, attribution seam.UsageAttribution) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.views[attribution.AttemptID] = &seam.UsageAttemptView{Attribution: attribution, Coverage: "unavailable"}
	return nil
}

func (u *goalAdmissionUsage) MarkEffect(context.Context, seam.OpaqueID, seam.UsageEffect) error {
	return nil
}

func (u *goalAdmissionUsage) Observe(_ context.Context, attempt seam.OpaqueID, observation seam.UsageObservation) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	view, ok := u.views[attempt]
	if !ok {
		return fmt.Errorf("usage observed for unknown attempt %s", attempt)
	}
	view.Counters, view.Coverage = observation.Counters, "complete"
	return nil
}

func (u *goalAdmissionUsage) FinishAttempt(context.Context, seam.OpaqueID, seam.UsageAttemptResult) error {
	return nil
}

func (u *goalAdmissionUsage) AttemptsByID(_ context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []seam.UsageAttemptView
	for _, id := range ids {
		if view, ok := u.views[id]; ok {
			out = append(out, *view)
		}
	}
	return out, nil
}

// attempts names the admitted attempts of an operation.
func (u *goalAdmissionUsage) attempts(op seam.OpaqueID) []seam.OpaqueID {
	u.mu.Lock()
	defer u.mu.Unlock()
	var out []seam.OpaqueID
	for id, view := range u.views {
		if view.Attribution.OperationID == op {
			out = append(out, id)
		}
	}
	return out
}

func (u *goalAdmissionUsage) ValueAttempts(context.Context, []seam.OpaqueID) (seam.UsageValuationReply, error) {
	return seam.UsageValuationReply{}, fmt.Errorf("goal accounting values captured attempts")
}

func (u *goalAdmissionUsage) ValueCapturedAttempts(_ context.Context, attempts []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	out := seam.UsageValuationReply{Attempts: []seam.UsageAttemptValuation{}}
	usd := "USD"
	for _, attempt := range attempts {
		id := attempt.Attribution.AttemptID
		if attempt.Counters.TotalTokens == nil {
			continue
		}
		cents := goalAdmissionCents(*attempt.Counters.TotalTokens)
		amount := fmt.Sprintf("%d.%02d", cents/100, cents%100)
		out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI,
			Estimate: &seam.PricingEstimate{EstimateID: "estimate-" + id, AttemptID: id, Coverage: "complete", Currency: &usd, Amount: &amount}})
	}
	return out, nil
}

// goalAdmissionJobs answers like the Jobs store: a worker's run was submitted
// by the caller operation the test names, keyed by the worker's work origin.
type goalAdmissionJobs struct {
	mu      *sync.Mutex
	callers map[seam.OpaqueID]seam.DAGGoalSource
}

func (j goalAdmissionJobs) ReadDAGGoalSource(_ context.Context, worker seam.DAGWorkerIdentity) (seam.DAGGoalSource, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if worker.Origin.Work == nil {
		return seam.DAGGoalSource{}, fmt.Errorf("the worker has no work origin")
	}
	source, ok := j.callers[worker.Origin.Work.WorkOriginID]
	if !ok {
		return seam.DAGGoalSource{}, fmt.Errorf("no Jobs run submitted work origin %s", worker.Origin.Work.WorkOriginID)
	}
	source.OperationID = worker.OperationID
	return source, nil
}

// goalAdmissionPermit is the accepted work admission a spawned child or a Jobs
// worker carries into SendWork.
type goalAdmissionPermit struct{ command seam.SendCommand }

func (*goalAdmissionPermit) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (p *goalAdmissionPermit) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	return p.command, nil, nil
}
func (*goalAdmissionPermit) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	return nil, nil
}
func (*goalAdmissionPermit) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	return nil, nil, nil
}

// apply runs an operator goal command (pause, resume) at the goal's current revision.
func (r *goalAdmissionRig) apply(id seam.OpaqueID, action seam.GoalAction) {
	r.t.Helper()
	if _, err := r.goals.ApplyGoal(r.ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: id, Action: action, GoalID: r.goal.GoalID, GoalRevision: r.accounting().Revision},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}); err != nil {
		r.t.Fatalf("%s: %v", action, err)
	}
}

// queue puts one woken item (an agent message, a Jobs result, review
// feedback, or the person's own message) in a conversation's inbox, ready
// for the inbox to start the turn it wakes.
func (r *goalAdmissionRig) queue(conversation, agent seam.OpaqueID, origin seam.InboxOrigin) seam.AttachmentCoordinate {
	r.t.Helper()
	coord := r.endpoint
	coord.ConversationID = conversation
	cmd := r.command(conversation, agent, &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord})
	r.store.queue(seam.InboxItem{ItemID: seam.NewOpaqueID(), ConversationID: conversation, Origin: origin, State: seam.InboxStatePending, Content: cmd.Input, Send: &cmd})
	r.a.rememberInboxOwner(coord)
	return coord
}

// wake queues one woken item and starts the inbox turn, as the inbox pump
// does, and waits for the turn to end.
func (r *goalAdmissionRig) wake(conversation, agent seam.OpaqueID, origin seam.InboxOrigin) seam.OpaqueID {
	r.t.Helper()
	coord := r.queue(conversation, agent, origin)
	r.a.startInboxTurn(coord)
	select {
	case op := <-r.terminal:
		if left := r.store.pending(conversation); left != 0 {
			r.t.Fatalf("woken turn in %s left %d items queued", conversation, left)
		}
		return op
	case <-time.After(10 * time.Second):
		r.t.Fatalf("woken turn in %s did not end; %d items queued", conversation, r.store.pending(conversation))
	}
	return ""
}

// noTurn fails if a turn started in the conversation: one is running, or one
// already ended.
func (r *goalAdmissionRig) noTurn(conversation seam.OpaqueID) {
	r.t.Helper()
	r.a.mu.Lock()
	for _, op := range r.a.inFlight {
		if op.conversationID == conversation {
			r.a.mu.Unlock()
			r.t.Fatalf("a turn started in %s: operation %s", conversation, op.operationID)
		}
	}
	r.a.mu.Unlock()
	select {
	case op := <-r.terminal:
		r.t.Fatalf("a turn ran while %s was held: operation %s", conversation, op)
	default:
	}
}
