package conversation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func TestGoalChildWakeBudgetAndStopWitness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	conv, home, parent, endpoint := conversation.GoalChildWitnessSetup(t)
	logs := &passLog{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	goal := goalruntime.New(goals.NewStore(home, witnessTarget{}, log), nil)
	usageStore := usage.NewStore(home, log)
	goal.SetUsageReader(usageStore)
	goal.SetActiveTimeHome(home)
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: endpoint.PrincipalID, DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "witness child wake", Target: seam.GoalTarget{StandingAgentID: parent.StandingAgentID, Original: parent},
		Budgets: []seam.GoalBudget{{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "1000", Unit: "tokens"}}}
	created, err := goal.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	witnessOK(t, err)
	query := seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: endpoint.PrincipalID, Limit: 1}
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-ANTHROPIC-API-MESSAGES", RouteGeneration: 1, VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	intent := seam.WorkBindingIntent{ModelBindingID: binding.ModelBindingID, AccountID: binding.AccountID, RouteInstanceID: binding.RouteInstanceID, RouteTypeID: binding.RouteTypeID, VendorModelID: binding.VendorModelID,
		ExecutionMode: binding.ExecutionMode, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	conv.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	conv.SetWorkDispatchValidator(func(context.Context, seam.WorkBindingIntent, seam.Accepted) error { return nil })

	// The stub provider is the only provider boundary. A new store opened at
	// handoff must already see the wake attempt's membership, without a flush.
	adapter := witnessProvider{observe: func(ctx context.Context, req seam.DispatchRequest) error {
		if len(req.Command.InboxBatch) != 1 || req.Command.InboxBatch[0].Origin != seam.InboxOriginWake {
			return nil
		}
		view, err := goals.NewStore(home, witnessTarget{}, log).ReadGoal(ctx, query)
		if err != nil {
			return err
		}
		if len(view.Goals) != 1 {
			return fmt.Errorf("goal missing at provider handoff")
		}
		delegated := 0
		for _, member := range view.Goals[0].UsageMemberships {
			if member.WorkRole == "delegated" {
				delegated++
			}
		}
		if delegated != 2 {
			return fmt.Errorf("durable wake membership missing at handoff: %v", view.Goals[0].UsageMemberships)
		}
		return nil
	}}
	terminal := make(chan seam.OpaqueID, 8)
	providers := providerruntime.New(providerruntime.Options{})
	defer providers.Close()
	key := providerruntime.ResourceKey{RouteInstanceID: binding.RouteInstanceID, Generation: binding.RouteGeneration}
	prepared, err := providers.Prepare(1, []providerruntime.PreparedBinding{{Binding: binding, Metadata: seam.UsageBindingMetadata{VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api"},
		CredentialReference: "credential", CredentialGeneration: 1, ExpectedAuthClass: seam.AuthClassAPIKey, Credential: witnessCredential{}, Adapter: adapter}},
		[]providerruntime.ResourceOwner{{Key: key, Close: func(context.Context) error { return nil }}})
	witnessOK(t, err)
	_, err = providers.Activate(ctx, 0, prepared, func(context.Context, providerruntime.ActivationProposal) (providerruntime.CommitState, error) {
		return providerruntime.Committed, nil
	})
	witnessOK(t, err)
	msg := message.New(message.Config{Runtime: providers, Store: conv, Journal: conv, LiveControls: conv, UsageStore: usageStore,
		GoalExecutions: goal, GoalContinuations: goal, GoalUsage: goal, Goals: goal, Classifier: witnessClassifier{},
		ConfigRevision: seam.ConfigRevisionInt(1), Logger: log, OnTerminal: func(op seam.OpaqueID) { terminal <- op }})
	defer msg.Close()
	conv.SetAgentActivityReader(msg)
	goal.SetCanceler(msg)
	next := func() seam.OpaqueID {
		t.Helper()
		select {
		case op := <-terminal:
			return op
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ""
		}
	}
	submit := func(coord seam.AttachmentCoordinate, content string) seam.OpaqueID {
		t.Helper()
		id := seam.NewOpaqueID()
		_, err := msg.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: id, Mode: "accumulate", Content: seam.TextContent(content), FallbackBinding: &binding})
		witnessOK(t, err)
		return id
	}

	parentAttachment := conversation.GoalChildWitnessAttach(t, endpoint, parent.ConversationID)
	submit(parentAttachment, "parent turn")
	parentOp := next()
	snapshot, err := goal.GoalExecutionForOperation(ctx, parentOp)
	witnessOK(t, err)
	if !snapshot.Selected {
		t.Fatal("parent operation did not select its goal")
	}
	producer, _, _, err := conv.OpenMessageWorkProducer(ctx, ctx, parentOp)
	witnessOK(t, err)
	child, err := conv.AdmitExecutableSelectionChild(ctx, producer, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1,
		Source: parent, Destination: parent, ChildStandingAgentID: seam.StandingAgentID, Binding: intent, Input: seam.TextContent("child invocation")}, &intent, nil,
		conversation.ChildAdmissionCommitHook{Link: func(ctx context.Context, admission seam.ChildAdmission) error {
			_, found, err := goal.LinkGoalChildOriginToParentOperation(ctx, parentOp, admission.WorkOriginID)
			if err == nil && !found {
				return fmt.Errorf("parent operation has no goal")
			}
			return err
		}, Activate: func(ctx context.Context, child seam.ChildAdmission, publish func() error) error {
			return goal.ActivateGoalChild(ctx, snapshot.Snapshot, child.WorkOriginID, publish)
		}})
	witnessOK(t, err)
	plan, err := conv.PrepareWorkExecutionPlan(ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID, ProducerRevision: 1, ExpectedConfigRevision: 1, Target: child.Child})
	witnessOK(t, err)
	dispatch, err := conv.NewWorkDispatch(producer, endpoint, plan)
	witnessOK(t, err)
	_, err = msg.SendWork(ctx, dispatch, witnessSink{})
	witnessOK(t, err)
	childOp := next()
	childProducer, _, _, err := conv.OpenMessageWorkProducer(ctx, ctx, childOp)
	witnessOK(t, err)
	coord := conversation.GoalChildWitnessAttach(t, endpoint, child.Child.ConversationID)
	assertBudget := func(parentSnapshot seam.GoalExecutionSnapshot, want string) seam.GoalView {
		t.Helper()
		err := goal.ObserveTerminal(ctx, ctx, conv, parentSnapshot, seam.SendCommand{ConversationID: parent.ConversationID}, binding, intent, nil, 1, seam.OutcomeCompleted, nil, false)
		witnessOK(t, err)
		page, err := goal.ReadGoal(ctx, query)
		witnessOK(t, err)
		view := page.Goals[0]
		if len(view.BudgetObservations) != 1 || view.BudgetObservations[0].ObservedValue == nil || *view.BudgetObservations[0].ObservedValue != want {
			t.Fatalf("budget observation = %+v, want %s", view.BudgetObservations, want)
		}
		return view
	}
	assertBudget(snapshot.Snapshot, "22")
	wake := func() seam.OpaqueID {
		t.Helper()
		w, err := conv.AdmitWake(ctx, childProducer, seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1,
			Source: child.Child, Destination: child.Child, Binding: intent, Input: seam.TextContent("automatic wake")})
		witnessOK(t, err)
		witnessOK(t, msg.ResumePendingInbox(ctx, endpoint))
		return w.WorkOriginID
	}
	first := wake()
	operation := next()
	attempts, err := usageStore.AttemptsByOperation(ctx, operation)
	witnessOK(t, err)
	page, err := goal.ReadGoal(ctx, query)
	witnessOK(t, err)
	view := page.Goals[0]
	if count := view.Accounting.Counters.TotalTokens; count == nil || *count != 33 {
		logs.mu.Lock()
		t.Log(logs.buf.String())
		logs.mu.Unlock()
		t.Fatalf("parent accounting after child wake = %v, want 33 tokens", count)
	}
	if item, ok := conv.ReadInboxItem(first); !ok || item.State != seam.InboxStateDelivered || len(attempts) != 1 ||
		!slices.Contains(view.UsageAttemptIDs, attempts[0].Attribution.AttemptID) {
		t.Fatalf("wake delivery %v, attempts %d, linked IDs %v", item.State, len(attempts), view.UsageAttemptIDs)
	}
	submit(parentAttachment, "next parent turn")
	boundary, err := goal.GoalExecutionForOperation(ctx, next())
	witnessOK(t, err)
	view = assertBudget(boundary.Snapshot, "44")
	t.Logf("goal %s child %s wake %s accounted for 11 tokens (22 -> 33), budget observed 44 at the next parent boundary", created.GoalID, coord.ConversationID, operation)

	control := func(action seam.GoalAction, revision uint64) seam.GoalReceipt {
		t.Helper()
		receipt, err := goal.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.NewOpaqueID(), Action: action, GoalID: created.GoalID, GoalRevision: revision}, operator)
		witnessOK(t, err)
		return receipt
	}
	paused := control(seam.GoalPause, view.Revision)
	saved, err := home.Jobs.Read(string(created.GoalID))
	witnessOK(t, err)
	unreadable := saved
	unreadable.Body = json.RawMessage("{}")
	witnessOK(t, home.Jobs.Write(unreadable))
	held := wake()
	awaitChildWitnessLog(t, ctx, logs, "message: queued work held by goal")
	operatorID := submit(coord, "operator input")
	next()
	if item, _ := conv.ReadInboxItem(operatorID); item.State != seam.InboxStateDelivered {
		t.Fatalf("operator input state %s", item.State)
	}
	assertPending := func() {
		t.Helper()
		if item, ok := conv.ReadInboxItem(held); !ok || item.State != seam.InboxStatePending || item.OperationID != "" {
			t.Fatalf("held item %s was claimed or lost: state %v operation %s", held, item.State, item.OperationID)
		}
	}
	assertPending()
	t.Logf("unreadable goal held %s in pending state while operator item %s was delivered", held, operatorID)
	witnessOK(t, home.Jobs.Write(saved))
	stopped := control(seam.GoalStop, paused.Revision)
	awaitChildWitnessLog(t, ctx, logs, "stopped goal's work retained")
	assertPending()
	notices, err := conv.ListConversationNotices(ctx, coord)
	witnessOK(t, err)
	if !slices.ContainsFunc(notices, func(n seam.ConversationNotice) bool { return n.Message == seam.GoalChildHeldMessage(seam.GoalStopped) }) {
		t.Fatalf("child did not retain the Stop note: %+v", notices)
	}
	t.Logf("Stop %s retained pending item %s and wrote the note to child %s", stopped.ReceiptID, held, coord.ConversationID)
}

func witnessOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func awaitChildWitnessLog(t *testing.T, ctx context.Context, log *passLog, value string) {
	t.Helper()
	for {
		log.mu.Lock()
		seen := strings.Contains(log.buf.String(), value)
		log.mu.Unlock()
		if seen {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("missing receipt %q: %v", value, ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

type witnessTarget struct{}

func (witnessTarget) ResolveGoalTarget(_ context.Context, principal, agent seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: agent, Original: original, Current: original, ChainState: "original"}, nil
}

type witnessProvider struct {
	observe func(context.Context, seam.DispatchRequest) error
}

func (witnessProvider) BindingID() seam.OpaqueID { return "binding" }
func (p witnessProvider) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := p.observe(ctx, req); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	input, output, total := int64(10), int64(1), int64(11)
	err := req.UsageObserver.Observe(ctx, seam.UsageObservation{Source: "provider", SourceKey: "witness",
		Scope: "request_cumulative", Complete: true, EvidenceClass: "provider_reported", ObservedAt: time.Now().UTC(),
		Counters: seam.UsageCounters{InputTokens: &input, OutputTokens: &output, TotalTokens: &total}})
	if err != nil {
		return seam.DispatchOutcome{}, err
	}
	err = sink.Emit(seam.StreamEvent{EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	reply := seam.TextContent("acknowledged")
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonEndTurn, AssistantContent: &reply}, err
}

type witnessCredential struct{}

func (witnessCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (witnessCredential) Generation() int64                       { return 1 }
func (witnessCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }

type witnessClassifier struct{}

func (witnessClassifier) Classify(ctx context.Context, e seam.ClassificationEvidence) seam.TypedError {
	return outcome.Classify(ctx, e)
}

type witnessSink struct{}

func (witnessSink) Accepted(seam.Accepted) error { return nil }
func (witnessSink) Emit(seam.StreamEvent) error  { return nil }
func (witnessSink) Result(seam.Result) error     { return nil }
func (witnessSink) Error(seam.ErrorEvent) error  { return nil }
