package dag

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	dagcore "github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type mergeCallerFixture struct {
	accepted seam.Accepted
	authErr  error
}

func (f *mergeCallerFixture) ReadAcceptedToolCaller(context.Context, seam.LiveControlActor) (seam.Accepted, error) {
	return f.accepted, nil
}
func (f *mergeCallerFixture) ValidateDAGReplayActor(context.Context, seam.LiveControlActor, seam.SurfaceEndpoint) error {
	return f.authErr
}

type mergeTargetFixture struct{ target seam.GoalTarget }

func (f mergeTargetFixture) ResolveGoalTarget(context.Context, seam.OpaqueID, seam.OpaqueID, seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return f.target, nil
}

type mergeGoalFixture struct{ view seam.GoalView }

func (f *mergeGoalFixture) ReadGoal(context.Context, seam.GoalReadQuery) (seam.GoalReadReply, error) {
	return seam.GoalReadReply{Goals: []seam.GoalView{f.view}}, nil
}

type mergeStoreFixture struct {
	owner   dagcore.MergeConflictOwner
	cause   seam.TypedError
	seen    dagcore.MergeResolution
	refresh dagcore.MergeConflictRefreshReceipt
}

func (f *mergeStoreFixture) ReadMergeConflict(ctx context.Context, key dagcore.MergeConflictKey, qualify dagcore.MergeConflictQualifier) (dagcore.MergeConflictSnapshot, error) {
	if err := qualify(ctx, f.owner); err != nil {
		return dagcore.MergeConflictSnapshot{}, err
	}
	r := dagcore.MergeConflictSnapshot{MergeConflictKey: key, Owner: f.owner,
		Pair: gitworktree.HeldStart{Into: "into", Tip: "tip", Files: []string{"conflict.txt"}}}
	if f.cause.Code != "" {
		return r, f.cause
	}
	return r, nil
}

func (f *mergeStoreFixture) RefreshMergeConflict(ctx context.Context, key dagcore.MergeConflictKey, _ seam.OpaqueID, qualify dagcore.MergeConflictQualifier) (dagcore.MergeConflictRefreshReceipt, error) {
	if err := qualify(ctx, f.owner); err != nil {
		return dagcore.MergeConflictRefreshReceipt{}, err
	}
	return f.refresh, nil
}

func (f *mergeStoreFixture) ResolveMergeConflict(ctx context.Context, req dagcore.MergeResolution, qualify dagcore.MergeConflictQualifier) (dagcore.MergeResolutionReceipt, error) {
	if err := qualify(ctx, f.owner); err != nil {
		return dagcore.MergeResolutionReceipt{}, err
	}
	f.seen = req
	if f.cause.Code != "" {
		return dagcore.MergeResolutionReceipt{}, f.cause
	}
	return dagcore.MergeResolutionReceipt{MergeConflictKey: req.MergeConflictKey, ID: "receipt", Into: req.Into,
		Tip: req.Tip, Commit: req.Commit, Start: "start", Outcome: "start_ready"}, nil
}

func TestMergeConflictHandlerQualifiesAcceptedOwnerAndPreservesOutcomes(t *testing.T) {
	ctx := context.Background()
	principal := seam.OpaqueID("principal")
	original := seam.ConversationCoordinate{ConversationID: "old", StandingAgentID: "owner", HeadID: "old-head", Generation: 2}
	current := seam.ConversationCoordinate{ConversationID: "current", StandingAgentID: "owner", HeadID: "current-head", Generation: 3}
	target := seam.GoalTarget{PrincipalID: principal, StandingAgentID: current.StandingAgentID, Original: original,
		Current: current, ChainState: "committed_successors"}
	caller := &mergeCallerFixture{}
	core := &mergeStoreFixture{owner: dagcore.MergeConflictOwner{Parent: original, Principal: string(principal)}}
	goal := &mergeGoalFixture{view: seam.GoalView{GoalID: "goal", Revision: 9, Target: target, State: seam.GoalActive}}
	cfg := Config{Store: caller, Control: struct{ seam.DAGControl }{}, Lifetime: ctx,
		ReadConfig:     func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil },
		MergeConflicts: core, MergeOwnerTargets: mergeTargetFixture{target}, MergeOwnerGoals: goal}
	handle := Handler(cfg)
	call := func(action, fields string, from seam.ConversationCoordinate, p seam.OpaqueID) (tools.ToolResult, error) {
		t.Helper()
		caller.accepted = seam.Accepted{ConversationID: from.ConversationID, StandingAgentID: from.StandingAgentID,
			ConversationHeadID: from.HeadID, ExpectedConversationGeneration: from.Generation}
		origin := &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: p}}}
		acceptedCtx := tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "accepted-operation", AcceptedOrigin: origin,
			StandingAgentID: from.StandingAgentID, ConfigRevision: seam.ConfigRevisionInt(2), ToolCallID: "call"})
		raw := `{"action":"` + action + `","run_id":"run","task_id":"task","hold_id":"hold"` + fields + `}`
		return handle(acceptedCtx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(raw)})
	}
	const read = "merge_conflict_read"
	for _, row := range []struct {
		name string
		from seam.ConversationCoordinate
		p    seam.OpaqueID
		want string
	}{
		{"old successor link", original, principal, "merge_conflict_not_owner"},
		{"parallel conversation with same standing agent", seam.ConversationCoordinate{ConversationID: "parallel", StandingAgentID: current.StandingAgentID, HeadID: current.HeadID, Generation: current.Generation}, principal, "merge_conflict_not_owner"},
		{"ancestor", seam.ConversationCoordinate{ConversationID: "prime", StandingAgentID: "prime", HeadID: "prime-head", Generation: 1}, principal, "merge_conflict_not_owner"},
		{"other principal", current, "other", "merge_conflict_owner_principal"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if result, err := call(read, "", row.from, row.p); err == nil || !strings.Contains(err.Error(), row.want) || result.Content != "" {
				t.Fatalf("unqualified caller: result=%+v, err=%v", result, err)
			}
		})
	}
	caller.authErr = errors.New("missing accepted tool proof")
	if _, err := call(read, "", current, principal); !errors.Is(err, caller.authErr) {
		t.Fatalf("caller without proven tool start: %v", err)
	}
	caller.authErr = nil
	if result, err := call(read, "", current, principal); err != nil || !strings.Contains(result.Content, `"into_commit":"into"`) {
		t.Fatalf("current committed successor: %s, %v", result.Content, err)
	}
	refreshWire := struct {
		dagcore.MergeConflictKey
		ID      seam.OpaqueID                  `json:"id"`
		Outcome string                         `json:"outcome"`
		Current *dagcore.MergeConflictSnapshot `json:"current_conflict"`
	}{MergeConflictKey: dagcore.MergeConflictKey{RunID: "run", TaskID: "task", HoldID: "hold"},
		ID: "refresh-receipt", Outcome: "inputs_current", Current: &dagcore.MergeConflictSnapshot{
			MergeConflictKey: dagcore.MergeConflictKey{RunID: "run", TaskID: "task", HoldID: "hold"},
			Pair:             gitworktree.HeldStart{Into: "into", Tip: "tip", Files: []string{"conflict.txt"}}}}
	refreshJSON, err := json.Marshal(refreshWire)
	if err != nil || json.Unmarshal(refreshJSON, &core.refresh) != nil {
		t.Fatalf("prepare current-input route receipt: %s, %v", refreshJSON, err)
	}
	if result, err := call("merge_conflict_refresh", "", current, principal); err != nil ||
		!strings.Contains(result.Content, `"outcome":"inputs_current"`) || !strings.Contains(result.Content, `"current_conflict"`) {
		t.Fatalf("rendered current-input refresh receipt: %s, %v", result.Content, err)
	}
	// A goal owns this run even if the submitting conversation was delegated.
	core.owner.Parent = seam.ConversationCoordinate{ConversationID: "delegate", StandingAgentID: "delegate"}
	core.owner.GoalID, core.owner.GoalRevision = "goal", 7
	const resolve = "merge_conflict_resolve"
	commit := strings.Repeat("a", 40)
	fields := `,"into_commit":"into","predecessor_tip":"tip","resolution_commit":"` + commit + `"`
	goal.view.Target.PrincipalID = "other"
	if _, err := call(resolve, fields, current, principal); err == nil || !strings.Contains(err.Error(), "merge_conflict_goal_unverified") {
		t.Fatalf("different goal principal: %v", err)
	}
	goal.view.Target.PrincipalID = principal
	goal.view.State = seam.GoalStopped
	if _, err := call(resolve, fields, current, principal); err == nil || !strings.Contains(err.Error(), "merge_conflict_goal_inactive") {
		t.Fatalf("stopped goal: %v", err)
	}
	goal.view.State = seam.GoalActive
	core.cause = mergeOwnerRefusal("start_predecessor_ref_moved", "The input moved.")
	if result, err := call(read, "", current, principal); err != nil || !strings.Contains(result.Content, `"type":"start_predecessor_ref_moved"`) ||
		!strings.Contains(result.Content, `"hold_id":"hold"`) {
		t.Fatalf("qualified reconstruction failure: %s, %v", result.Content, err)
	}
	if _, err := call(resolve, fields, current, principal); err == nil || !strings.Contains(err.Error(), "start_predecessor_ref_moved") {
		t.Fatalf("resolution failure lost its cause: %v", err)
	}
	core.cause = seam.TypedError{}
	result, err := call(resolve, fields, current, principal)
	var receipt dagcore.MergeResolutionReceipt
	if err != nil || json.Unmarshal([]byte(result.Content), &receipt) != nil || receipt.ID != "receipt" ||
		receipt.HoldID != "hold" || receipt.Commit != commit || receipt.Outcome != "start_ready" ||
		core.seen.OperationID != "accepted-operation" {
		t.Fatalf("resolution result=%s request=%+v err=%v", result.Content, core.seen, err)
	}
}
