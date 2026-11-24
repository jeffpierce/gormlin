package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type childStopGoalResolver struct{}

func (childStopGoalResolver) ResolveGoalTarget(_ context.Context, principal, agent seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: agent, Original: original, Current: original, ChainState: "current"}, nil
}

func TestGoalChildNotFoundRemainsPendingForExactObservation(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := goals.NewStore(h, childStopGoalResolver{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"}
	spec := seam.GoalSpec{Objective: "synthetic goal", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	authority := message.New(message.Config{})
	t.Cleanup(authority.Close)
	runtime := goalruntime.New(store, authority)
	operation := seam.OpaqueID("exact-child-operation")
	if err := cancelGoalChild(ctx, created.GoalID, operation, authority, runtime); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("unavailable cancellation reported as confirmed: %v", err)
	}
	store = goals.NewStore(h, childStopGoalResolver{}, nil)
	read := func() seam.GoalCancellationObservation {
		t.Helper()
		page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "principal", Limit: 1, Projection: seam.GoalReadDetail})
		if err != nil || len(page.Goals) != 1 || len(page.Goals[0].Cancellations) != 1 {
			t.Fatalf("read goal cancellation: %+v, %v", page, err)
		}
		return page.Goals[0].Cancellations[0]
	}
	pending := read()
	if pending.OperationID != operation || pending.State != "dispatch_pending" || !strings.Contains(pending.Cause, "not_found") {
		t.Fatalf("not_found was not retained as unconfirmed: %+v", pending)
	}
	if err := store.RecordGoalCancellation(ctx, seam.GoalCancellationObservation{GoalID: created.GoalID, OperationID: operation, State: string(seam.CancelledBeforeStart), ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("later exact-operation observation was refused: %v", err)
	}
	observed := read()
	if observed.OperationID != operation || observed.State != string(seam.CancelledBeforeStart) || observed.Cause != "" {
		t.Fatalf("later observation did not replace pending: %+v", observed)
	}
	pendingOperation := seam.OpaqueID("unsettled-admission-operation")
	if err := recordGoalChildStopUncertainty(ctx, goalruntime.New(store, authority), created.GoalID, "child", &seam.WorkAdmissionUnsettledError{OperationID: pendingOperation, Cause: errors.New("synthetic")}); err != nil {
		t.Fatalf("retaining unsettled admission: %v", err)
	}
	page, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "principal", Limit: 1, Projection: seam.GoalReadDetail})
	if err != nil || len(page.Goals) != 1 || len(page.Goals[0].Cancellations) != 2 {
		t.Fatalf("read unsettled admission: %+v, %v", page, err)
	}
	got := page.Goals[0].Cancellations[1]
	if got.OperationID != pendingOperation || got.State != "dispatch_pending" || !strings.Contains(got.Cause, "still being started when Stop arrived") {
		t.Fatalf("unsettled operation or cause was lost: %+v", got)
	}
}
