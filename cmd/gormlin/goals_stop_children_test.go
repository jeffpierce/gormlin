package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/conversation"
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
	if err := cancelGoalChild(ctx, created.GoalID, operation, authority, runtime); err != nil {
		t.Fatalf("missing child cancellation should remain pending without failing Stop: %v", err)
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
	if pending.OperationID != operation || pending.State != "dispatch_pending" || pending.Cause != "" {
		t.Fatalf("not_found cause reached the retained observation: %+v", pending)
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

func TestGoalStopRouteHidesMissingChildCauseAndKeepsReceiptLog(t *testing.T) {
	ctx := context.Background()
	var output routePoolTestLogBuffer
	log := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })

	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"}
	store := goals.NewStore(h, childStopGoalResolver{}, log)
	spec := seam.GoalSpec{Objective: "synthetic goal", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coord}}
	created, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create-route", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	origin := seam.OpaqueID("child-origin")
	if err := store.LinkGoalChildOrigin(ctx, created.GoalID, created.Revision, origin); err != nil {
		t.Fatal(err)
	}
	messages := message.New(message.Config{})
	t.Cleanup(messages.Close)
	runtime := goalruntime.New(store, messages)
	operation := seam.OpaqueID("exact-child-operation")
	runtime.SetChildStopper(func(ctx context.Context, goal seam.OpaqueID, refs []seam.GoalChildOriginReference) error {
		if len(refs) != 1 || refs[0].WorkOriginID != origin || refs[0].State != "outstanding" {
			return errors.New("goal Stop did not pass the retained child origin")
		}
		return cancelGoalChild(ctx, goal, operation, messages, runtime)
	})

	page := &routePoolTestPage{replies: make(chan json.RawMessage, 2)}
	lanes := bridge.NewLanes(log)
	var conversations *conversation.Store
	bridge.Attach(page, bridge.Deps{GoalAuthority: runtime, Endpoint: &seam.SurfaceEndpoint{
		EndpointID: "endpoint", PrincipalID: "principal", HostID: "host",
	}, Conversations: conversations, Lanes: lanes, Log: log})
	command := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop-route", Action: seam.GoalStop, GoalID: created.GoalID}
	_, request := bridge.OutboundWire(bridge.KindCommand, seam.SchemaGoalsApply, "c18-stop", seam.GoalsRequest{
		ConversationID: coord.ConversationID, StandingAgentID: coord.StandingAgentID, Command: &command,
	})
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	page.inbound(string(bridge.KindCommand), raw)
	var wire json.RawMessage
	select {
	case wire = <-page.replies:
	case <-time.After(2 * time.Second):
		t.Fatal("goal Stop route did not reply")
	}
	reply, err := bridge.Decode(string(bridge.KindReply), wire)
	if err != nil {
		t.Fatal(err)
	}
	var outcome seam.GoalCommandOutcome
	if err := json.Unmarshal(reply.Payload, &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.State != seam.GoalStopped || outcome.FollowUpFailure != nil {
		t.Fatalf("goal Stop exposed a missing-child follow-up failure: %+v", outcome)
	}
	detail, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "principal", Limit: 1, Projection: seam.GoalReadDetail})
	if err != nil || len(detail.Goals) != 1 || len(detail.Goals[0].Cancellations) != 1 {
		t.Fatalf("read retained cancellation: %+v, %v", detail, err)
	}
	observation := detail.Goals[0].Cancellations[0]
	if observation.OperationID != operation || observation.State != "dispatch_pending" || observation.Cause != "" {
		t.Fatalf("missing-child cause reached the operator observation: %+v", observation)
	}
	logs := output.String()
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "goal conversation child stop handling incomplete") ||
		!strings.Contains(logs, "cause=message_cancel_not_found") || !strings.Contains(logs, "receipt=true") ||
		!strings.Contains(logs, "goal conversation child stop observations recorded") || strings.Contains(logs, "stop handling finished") {
		t.Fatalf("missing-child warning or accurate follow-up log was absent: %s", logs)
	}
}
