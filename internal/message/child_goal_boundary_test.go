package message

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOrdinaryChildRedispatchRescopesLateGoalHold(t *testing.T) {
	for _, action := range []seam.GoalAction{seam.GoalPause, seam.GoalStop} {
		t.Run(string(action), func(t *testing.T) {
			r := childRedispatchRig(t)
			owner := &childBoundaryInbox{goalAdmissionStore: r.store}
			r.a.store = owner
			usage := &childBoundaryUsage{goalWakeUsageRecorder: goalWakeUsageRecorder{goalAdmissionUsage: r.usage}}
			r.a.usageStore = usage
			revision := r.accounting().Revision
			usage.afterBegin = func(ctx context.Context) error {
				usage.afterBegin = nil
				_, err := r.goals.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "late-hold",
					GoalID: r.goal.GoalID, GoalRevision: revision, Action: action}, childHoldOperator())
				return err
			}
			cmd := r.command("child-conversation", "helper", &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: r.endpoint})
			cmd.Origin.ConversationID = cmd.ConversationID
			op := &opState{operationID: seam.NewOpaqueID(), traceID: "00112233445566778899aabbccddeeff", commandID: cmd.CommandID,
				conversationID: cmd.ConversationID, configRevision: seam.ConfigRevisionInt(1)}
			cmd.OperationID, cmd.TraceID = op.operationID, op.traceID
			binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: r.choice.AccountID, RouteTypeID: r.choice.RouteTypeID,
				RouteInstanceID: r.choice.RouteInstanceID, RouteGeneration: r.choice.RouteGeneration, VendorModelID: r.choice.VendorModelID,
				ExecutionMode: seam.ExecutionModeOrdinary}
			working := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{
				{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("retained prior round")},
			}}
			for _, item := range []seam.InboxItem{
				{ItemID: "automatic", Origin: seam.InboxOriginOperator, SourceRef: seam.InboxSourceReviewFeedback, Content: seam.TextContent("held feedback")},
				{ItemID: "operator", Origin: seam.InboxOriginOperator, Content: seam.TextContent("direct input")},
			} {
				item.ConversationID = cmd.ConversationID
				r.store.queue(item)
			}
			var sent []string
			adapter := &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				for _, turn := range req.WorkingTurns.Turns {
					for _, block := range turn.Content.Blocks {
						sent = append(sent, block.Text)
					}
				}
				return r.provide(ctx, req, sink)
			}}
			job := &dispatchJob{op: op, cmd: cmd, binding: binding, working: working, segmentProviderEffect: true,
				provider: providerSnapshot{adapter: adapter, hasMetadata: true, metadata: seam.UsageBindingMetadata{
					VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api",
				}}}
			if err := r.a.prepareInboxBoundary(r.ctx, job, working); err != nil {
				t.Fatal(err)
			}
			req := seam.DispatchRequest{Binding: binding, Command: cmd, WorkingTurns: working, Credential: fakeHandle{ref: "credential", gen: 5}}
			out, err := r.a.dispatchWithUsage(r.ctx, job, adapter, req, &fakeSink{})
			if err != nil || out.TerminalEventType != seam.StreamMessageCompleted {
				t.Fatalf("redispatch: outcome=%+v err=%v", out, err)
			}
			if adapter.callCount() != 1 || !strings.Contains(strings.Join(sent, " "), "direct input") ||
				strings.Contains(strings.Join(sent, " "), "held feedback") || !slices.Equal(finishedItems(r), []seam.OpaqueID{"operator"}) {
				t.Fatalf("calls=%d provider input=%q delivered=%v", adapter.callCount(), sent, finishedItems(r))
			}
			pending, _ := owner.PrepareInboxStart(r.ctx, cmd.ConversationID)
			if len(pending) != 1 || pending[0].ItemID != "automatic" ||
				len(usage.results) != 2 || !usage.results[0].NoEffectQualified || usage.results[1].NoEffectQualified {
				t.Fatalf("pending=%v attempt outcomes=%+v", inboxIDs(pending), usage.results)
			}
			t.Logf("%s after claim: automatic row pending, one operator-only provider call, withheld attempt qualified no effect", action)
		})
	}
}

func childRedispatchRig(t *testing.T) *goalAdmissionRig {
	t.Helper()
	r := newGoalAdmissionRig(t, nil)
	lead := r.turn("goal-conversation", "lead")
	r.spawn(lead, "origin-child")
	r.work("child-conversation", "helper", goalAdmissionChild(lead, "origin-child"))
	r.a.activeWG.Wait()
	return r
}

func childHoldOperator() seam.GoalCommandContext {
	return seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true}
}

type childBoundaryInbox struct {
	*goalAdmissionStore
}

func (s *childBoundaryInbox) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, rev uint64) (seam.InboxBatch, error) {
	return s.PrepareInboxTurnScoped(ctx, target, rev, seam.InboxScopeAll)
}

func (s *childBoundaryInbox) PrepareInboxTurnScoped(_ context.Context, _ seam.LiveControlTarget, rev uint64, scope seam.InboxScope) (seam.InboxBatch, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var items []seam.InboxItem
	for i, row := range s.items["child-conversation"] {
		if row.State == seam.InboxStatePreparing || !scope.Takes(row) {
			continue
		}
		row.State = seam.InboxStatePreparing
		s.items["child-conversation"][i] = row
		items = append(items, row)
	}
	if len(items) == 0 {
		return seam.InboxBatch{}, nil
	}
	turn := &seam.WorkingTurn{Sequence: rev + 1, Role: seam.WorkingTurnUser, Content: seam.InboxContent(items)}
	for _, item := range items {
		turn.ControlLinks = append(turn.ControlLinks, seam.WorkingTurnControlLink{InboxItemID: item.ItemID})
	}
	return seam.InboxBatch{Items: items, Turn: turn, Revision: rev + 1}, nil
}

func (s *childBoundaryInbox) BindInboxAttempt(context.Context, []seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) error {
	return nil
}

func (s *childBoundaryInbox) FinishInbox(ctx context.Context, ids []seam.OpaqueID, op seam.OpaqueID, state seam.InboxState, cause string) error {
	if state != seam.InboxStatePending {
		return s.goalAdmissionStore.FinishInbox(ctx, ids, op, state, cause)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, item := range s.items["child-conversation"] {
		if slices.Contains(ids, item.ItemID) {
			item.State = seam.InboxStatePending
			s.items["child-conversation"][i] = item
		}
	}
	return nil
}

type childBoundaryUsage struct {
	goalWakeUsageRecorder
	results []seam.UsageAttemptResult
}

func (s *childBoundaryUsage) FinishAttempt(_ context.Context, _ seam.OpaqueID, result seam.UsageAttemptResult) error {
	s.results = append(s.results, result)
	return nil
}

type unreadableChildOwnership struct {
	seam.GoalExecutionSnapshotAuthority
	seam.GoalChildWakeAuthority
}

func (unreadableChildOwnership) GoalChildConversationGoals(seam.OpaqueID) ([]seam.OpaqueID, error) {
	return nil, errors.New("unrelated retained goal unreadable")
}

func TestUnreadableChildOwnershipAllowsOnlyDirectInput(t *testing.T) {
	r := newGoalAdmissionRig(t, nil)
	r.a.goalExecutions = unreadableChildOwnership{r.goals, r.goals}
	op := &opState{operationID: "op", conversationID: "other-conversation"}
	job := &dispatchJob{op: op}
	for _, tt := range []struct {
		name  string
		items []seam.InboxItem
		allow bool
	}{
		{"direct send", nil, true},
		{"operator inbox", []seam.InboxItem{{ItemID: "direct", Origin: seam.InboxOriginOperator}}, true},
		{"dag hold answer", []seam.InboxItem{{ItemID: "answer", Origin: seam.InboxOriginDAGHold}}, true},
		{"review feedback", []seam.InboxItem{{ItemID: "feedback", Origin: seam.InboxOriginOperator, SourceRef: seam.InboxSourceReviewFeedback}}, false},
		{"mixed", []seam.InboxItem{{ItemID: "direct", Origin: seam.InboxOriginOperator}, {ItemID: "wake", Origin: seam.InboxOriginJob}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			job.cmd.InboxBatch = tt.items
			if err := r.a.attributeGoalUsage(r.ctx, job, "attempt"); (err == nil) != tt.allow {
				t.Fatalf("attribution error=%v, allow=%v", err, tt.allow)
			}
		})
	}
	homes, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := homes.Jobs.Write(jobfiles.Job{ID: "unrelated-goal", Kind: goals.KindGoal, State: jobfiles.StateHeld, Body: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	runtime := goalruntime.New(goals.NewStore(homes, sameTarget{}, nil), nil)
	if _, err := runtime.GoalChildConversationGoals(op.conversationID); err == nil || !strings.Contains(err.Error(), "unrelated-goal") {
		t.Fatalf("expected an unreadable unrelated goal, got %v", err)
	}
	r.a.goalExecutions = runtime
	before := r.adapter.callCount()
	r.turn("other-conversation", "lead")
	if r.adapter.callCount() != before+1 {
		t.Fatal("the direct send did not reach the provider")
	}
	t.Log("the direct send reached the provider with an unrelated unreadable goal in the retained store")
}
