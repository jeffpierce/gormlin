package message

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		for _, stage := range []string{"before_attribution", "during_attribution"} {
			t.Run(string(action)+"/"+stage, func(t *testing.T) {
				r := childRedispatchRig(t)
				owner := &childBoundaryInbox{goalAdmissionStore: r.store}
				r.a.store = owner
				var sent string
				adapter := &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
					out, err := r.provide(ctx, req, sink)
					if err != nil {
						// Deliberately lose error identity and report a misleading start.
						started := true
						return seam.DispatchOutcome{Started: &started}, fmt.Errorf("adapter transport failed: %v", err)
					}
					sent += boundaryProviderText(req)
					return out, nil
				}}
				job, req, usage := claimChildRedispatch(t, r, adapter)
				hold := func() { r.apply("late-hold", action) }
				calls := 1
				if stage == "before_attribution" {
					usage.afterBegin = func(context.Context) error {
						usage.afterBegin = nil
						hold()
						return nil
					}
				} else {
					calls = 2 // The first adapter reaches BeforeEffect, then refuses.
					r.a.goalExecutions = &childBoundaryAttribution{Runtime: r.goals, onLookup: hold}
				}
				out, err := r.a.dispatchWithUsage(r.ctx, job, adapter, req, &fakeSink{})
				if err != nil || out.TerminalEventType != seam.StreamMessageCompleted {
					t.Fatalf("redispatch: outcome=%+v err=%v", out, err)
				}
				if adapter.callCount() != calls || !strings.Contains(sent, "direct input") || strings.Contains(sent, "held feedback") {
					t.Fatalf("adapter invocations=%d sent input=%q", adapter.callCount(), sent)
				}
				checkChildBoundarySettlement(t, r, usage, 1)
				t.Logf("%s %s: automatic input pending, direct input delivered, one usage effect and two distinct settlements", action, stage)
			})
		}
	}
}

func claimChildRedispatch(t *testing.T, r *goalAdmissionRig, adapter seam.ProviderAdapter) (*dispatchJob, seam.DispatchRequest, *childBoundaryUsage) {
	t.Helper()
	usage := &childBoundaryUsage{goalWakeUsageRecorder: goalWakeUsageRecorder{goalAdmissionUsage: r.usage}}
	r.a.usageStore = usage
	cmd := r.command("child-conversation", "helper", &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: r.endpoint})
	cmd.Origin.ConversationID = cmd.ConversationID
	op := &opState{operationID: seam.NewOpaqueID(), traceID: "00112233445566778899aabbccddeeff", commandID: cmd.CommandID,
		conversationID: cmd.ConversationID, configRevision: seam.ConfigRevisionInt(1),
		generalSettings: seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}}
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
	job := &dispatchJob{op: op, cmd: cmd, binding: binding, working: working, segmentProviderEffect: true,
		provider: providerSnapshot{adapter: adapter, hasMetadata: true, metadata: seam.UsageBindingMetadata{
			VendorID: "anthropic", BillingLaneID: "payer", IntendedClass: "metered-api",
		}}}
	if err := r.a.prepareInboxBoundary(r.ctx, job, working); err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Binding: binding, Command: cmd, WorkingTurns: working, Credential: fakeHandle{ref: "credential", gen: 5}}
	return job, req, usage
}

func boundaryProviderText(req seam.DispatchRequest) string {
	var sent strings.Builder
	for _, turn := range req.WorkingTurns.Turns {
		for _, block := range turn.Content.Blocks {
			sent.WriteString(block.Text)
		}
	}
	return sent.String()
}

func checkChildBoundarySettlement(t *testing.T, r *goalAdmissionRig, usage *childBoundaryUsage, withheld int) {
	t.Helper()
	pending, err := r.a.store.(seam.InboxStore).PrepareInboxStart(r.ctx, "child-conversation")
	if err != nil || !slices.Equal(inboxIDs(pending), []seam.OpaqueID{"automatic"}) ||
		!slices.Equal(finishedItems(r), []seam.OpaqueID{"operator"}) {
		t.Fatalf("pending=%v delivered=%v err=%v", inboxIDs(pending), finishedItems(r), err)
	}
	if len(usage.results) != withheld+1 || !usage.results[withheld-1].NoEffectQualified ||
		usage.results[withheld].NoEffectQualified ||
		slices.Contains(usage.effects, usage.finished[withheld-1]) ||
		!slices.Contains(usage.effects, usage.finished[withheld]) {
		t.Fatalf("results=%+v settled=%v effects=%v", usage.results, usage.finished, usage.effects)
	}
	if usage.finished[withheld-1] == usage.finished[withheld] {
		t.Fatalf("one attempt settled twice: %v", usage.finished)
	}
}

type childBoundaryAttribution struct {
	*goalruntime.Runtime
	onLookup func()
}

func (r *childBoundaryAttribution) GoalChildConversationGoals(conversation seam.OpaqueID) ([]seam.OpaqueID, error) {
	if hook := r.onLookup; hook != nil {
		r.onLookup = nil
		hook()
	}
	return r.Runtime.GoalChildConversationGoals(conversation)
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
	results  []seam.UsageAttemptResult
	effects  []seam.OpaqueID
	finished []seam.OpaqueID
}

func (s *childBoundaryUsage) MarkEffect(_ context.Context, id seam.OpaqueID, _ seam.UsageEffect) error {
	s.effects = append(s.effects, id)
	return nil
}

func (s *childBoundaryUsage) FinishAttempt(_ context.Context, id seam.OpaqueID, result seam.UsageAttemptResult) error {
	s.finished = append(s.finished, id)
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
