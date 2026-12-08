package goalruntime

import (
	"context"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pricedUsage prices each request at the estimate the test gives it, the way
// the pricing store values a captured attempt at published prices.
type pricedUsage struct{ amounts map[seam.OpaqueID]string }

func (p pricedUsage) ValueAttempts(context.Context, []seam.OpaqueID) (seam.UsageValuationReply, error) {
	return seam.UsageValuationReply{}, fmt.Errorf("the budget values captured attempts")
}

func (p pricedUsage) ValueCapturedAttempts(_ context.Context, attempts []seam.UsageAttemptView) (seam.UsageValuationReply, error) {
	out := seam.UsageValuationReply{Attempts: []seam.UsageAttemptValuation{}}
	usd := "USD"
	for _, attempt := range attempts {
		id := attempt.Attribution.AttemptID
		amount, ok := p.amounts[id]
		if !ok {
			continue
		}
		out.Attempts = append(out.Attempts, seam.UsageAttemptValuation{AttemptID: id, State: seam.UsageValuationEstimated, Kind: seam.PricingEstimatedAPI,
			Estimate: &seam.PricingEstimate{EstimateID: "estimate-" + id, AttemptID: id, Coverage: "complete", Currency: &usd, Amount: &amount}})
	}
	return out, nil
}

// Jeff's ruling (2026-12-07): a subagent's spending counts against its parent
// goal's budget. Every request below is linked the way the host links it: the
// goal store selects each operation's goal (CaptureGoalExecution, from
// internal/message/goal_execution.go), the spawn tool links the child's work
// origin to the parent operation (internal/tools/child/family.go), and the
// message authority writes the request under the selected snapshot
// (internal/message/goal_usage.go). The token and spend budgets must then see
// the parent's own request, a spawned child's, a Jobs worker's started from the
// goal's turn, and a grandchild's, with complete coverage.
func TestGoalBudgetCountsSubagentSpend(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	usage := &recordedUsage{views: map[seam.OpaqueID]seam.UsageAttemptView{}}
	prices := pricedUsage{amounts: map[seam.OpaqueID]string{}}
	r.SetUsageReader(usage)
	r.SetValuator(prices)

	coord := seam.ConversationCoordinate{ConversationID: "goal-conversation", StandingAgentID: "lead", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "ship the pilot", Target: seam.GoalTarget{StandingAgentID: "lead", Original: coord}, Budgets: []seam.GoalBudget{
		{BudgetID: "tokens", Kind: seam.GoalBudgetTokens, Limit: "1000000", Unit: "tokens"},
		{BudgetID: "spend", Kind: seam.GoalBudgetSpend, Limit: "100", Unit: "USD", Basis: seam.GoalBudgetEstimatedAPICost},
	}}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}

	capture := func(request seam.GoalExecutionCapture) seam.GoalExecutionSnapshot {
		t.Helper()
		request.PrincipalID = "p1"
		reply, err := r.CaptureGoalExecution(ctx, request)
		if err != nil || !reply.Selected {
			t.Fatalf("capture %s: %v %+v", request.OperationID, err, reply)
		}
		if reply.Snapshot.GoalID != created.GoalID {
			t.Fatalf("capture %s selected goal %s, want the parent goal %s", request.OperationID, reply.Snapshot.GoalID, created.GoalID)
		}
		return reply.Snapshot
	}
	// spawn links the child's work origin to the spawning operation, then enrolls
	// it, as the spawn tool's admission hooks do.
	spawn := func(parent seam.GoalExecutionSnapshot, origin seam.OpaqueID) {
		t.Helper()
		linked, found, err := r.LinkGoalChildOriginToParentOperation(ctx, parent.OperationID, origin)
		if err != nil || !found || linked.GoalID != created.GoalID {
			t.Fatalf("link %s under %s: %v found=%v %+v", origin, parent.OperationID, err, found, linked)
		}
		if err = r.ActivateGoalChild(ctx, parent, origin, func() error { return nil }); err != nil {
			t.Fatalf("enroll %s: %v", origin, err)
		}
	}
	var wantTokens int64
	var wantCents int
	// request is one finished provider request of the operation: it is written
	// under the operation's snapshot, then the usage store reports its counters
	// and the price store its estimate.
	request := func(snapshot seam.GoalExecutionSnapshot, attempt seam.OpaqueID, fresh, output int64, cents int) {
		t.Helper()
		if err := r.AttributeUsageAttempt(ctx, snapshot.GoalID, snapshot.GoalRevision, attempt, snapshot.WorkRole); err != nil {
			t.Fatalf("attribute %s: %v", attempt, err)
		}
		view := counted(string(attempt), 0, 0, fresh, output)
		view.Attribution.OperationID = snapshot.OperationID
		view.Attribution.Metadata = seam.UsageBindingMetadata{VendorID: "anthropic", IntendedClass: providerconfig.BillingMeteredAPI}
		usage.views[attempt] = view
		prices.amounts[attempt] = fmt.Sprintf("%d.%02d", cents/100, cents%100)
		wantTokens += fresh + output
		wantCents += cents
	}
	budgets := func(step string, linked int) {
		t.Helper()
		page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p1", StandingAgentID: "lead", Limit: 1})
		if err != nil || len(page.Goals) != 1 {
			t.Fatalf("%s: read: %v", step, err)
		}
		view := page.Goals[0]
		if len(view.UnallocatedUsageAttemptIDs) != 0 {
			t.Fatalf("%s: unallocated requests %v", step, view.UnallocatedUsageAttemptIDs)
		}
		got := map[string]seam.GoalBudgetObservation{}
		for _, o := range r.budgetObservations(ctx, view, time.Now().UTC()) {
			got[string(o.BudgetID)] = o
		}
		tokens, spend := got["tokens"], got["spend"]
		wantSpend := exactDecimal(big.NewRat(int64(wantCents), 100))
		if tokens.Coverage != "complete" || tokens.LinkedRequests != linked || valueOrEmpty(tokens.ObservedValue) != fmt.Sprint(wantTokens) {
			t.Fatalf("%s: token budget %+v (value %s), want %d requests, %d tokens, complete", step, tokens, valueOrEmpty(tokens.ObservedValue), linked, wantTokens)
		}
		if spend.Coverage != "complete" || spend.LinkedRequests != linked || valueOrEmpty(spend.ObservedValue) != wantSpend {
			t.Fatalf("%s: spend budget %+v (value %s), want %d requests, %s USD, complete", step, spend, valueOrEmpty(spend.ObservedValue), linked, wantSpend)
		}
	}

	// The goal's own turn.
	parent := capture(seam.GoalExecutionCapture{OperationID: "op-lead", StandingAgentID: "lead", ConversationID: "goal-conversation", WorkRole: "primary"})
	request(parent, "attempt-lead", 1000, 100, 150)
	budgets("the goal's own turn", 1)

	// (a) A child the goal's turn spawned: its operation inherits the parent's
	// snapshot through the child origin's message producer (the parent operation).
	spawn(parent, "origin-child")
	child := capture(seam.GoalExecutionCapture{OperationID: "op-child", StandingAgentID: "helper", ConversationID: "child-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-lead", InheritedWorkOriginID: "origin-child"})
	request(child, "attempt-child", 2000, 200, 275)
	request(child, "attempt-child-2", 500, 50, 25)
	budgets("a spawned child", 3)

	// (b) A Jobs worker of a run the goal's turn submitted: the run's caller is
	// the goal's operation.
	worker := capture(seam.GoalExecutionCapture{OperationID: "op-worker", StandingAgentID: "lead", ConversationID: "worker-conversation", WorkRole: "delegated",
		DAGSource: &seam.DAGGoalSource{RunID: "run1", TaskID: "task1", AttemptID: "task-attempt-1", WorkOriginID: "origin-worker", OperationID: "op-worker",
			PrincipalID: "p1", CallerOperationID: "op-lead", CallerToolCallID: "call-1", ParentConversationID: "goal-conversation", ParentStandingAgentID: "lead"}})
	request(worker, "attempt-worker", 4000, 400, 600)
	budgets("a Jobs worker", 4)

	// (c) A grandchild: the child's own turn spawned it.
	spawn(child, "origin-grandchild")
	grandchild := capture(seam.GoalExecutionCapture{OperationID: "op-grandchild", StandingAgentID: "helper", ConversationID: "grandchild-conversation", WorkRole: "delegated",
		InheritedParentOperationID: "op-child", InheritedWorkOriginID: "origin-grandchild"})
	request(grandchild, "attempt-grandchild", 8000, 800, 1225)
	budgets("a grandchild", 5)

	for _, s := range []seam.GoalExecutionSnapshot{child, worker, grandchild} {
		if s.WorkRole != "delegated" || s.GoalRevision != parent.GoalRevision {
			t.Fatalf("subagent snapshot %+v, want delegated at the parent's revision %d", s, parent.GoalRevision)
		}
	}
}
