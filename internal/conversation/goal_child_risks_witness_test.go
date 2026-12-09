package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type childWitnessCapture struct {
	*goalruntime.Runtime
	scenario           string
	home               *homes.Homes
	created            seam.GoalReceipt
	operator           seam.GoalCommandContext
	parentConversation seam.OpaqueID
	failChildLink      atomic.Bool
	raced              atomic.Bool
}

func (c *childWitnessCapture) CaptureGoalExecution(ctx context.Context, request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	if request.InheritedParentOperationID != "" {
		switch c.scenario {
		case "legacy", "legacy_archived":
			// Model the pre-upgrade capture: this invocation belongs to its
			// parent, but it adds no conversation IDs to the goal.
			reply, err := c.GoalExecutionForOperation(ctx, request.InheritedParentOperationID)
			reply.Snapshot.OperationID, reply.Snapshot.ConversationID = request.OperationID, request.ConversationID
			reply.Snapshot.WorkRole = "delegated"
			reply.Snapshot.ParentOperationID, reply.Snapshot.WorkOriginID = request.InheritedParentOperationID, request.InheritedWorkOriginID
			return reply, err
		case "save_retry":
			if c.failChildLink.CompareAndSwap(true, false) {
				return c.failLinkWrite(ctx, request)
			}
		}
	}
	if request.InheritedParentOperationID == "" && request.ConversationID != c.parentConversation && c.raced.CompareAndSwap(false, true) {
		switch c.scenario {
		case "pause_race":
			cmd := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "mid-capture-pause", GoalID: c.created.GoalID,
				GoalRevision: c.created.Revision, Action: seam.GoalPause}
			paused, err := c.ApplyGoal(ctx, cmd, c.operator)
			if err != nil {
				return seam.GoalExecutionCaptureReply{}, err
			}
			reply, captureErr := c.Runtime.CaptureGoalExecution(ctx, request)
			cmd.CommandID, cmd.GoalRevision, cmd.Action = "mid-capture-resume", paused.Revision, seam.GoalResume
			_, err = c.ApplyGoal(ctx, cmd, c.operator)
			return reply, errors.Join(captureErr, err)
		case "read_race":
			saved, err := c.home.Jobs.Read(string(c.created.GoalID))
			if err != nil {
				return seam.GoalExecutionCaptureReply{}, err
			}
			broken := saved
			broken.Body = json.RawMessage("{}")
			if err := c.home.Jobs.Write(broken); err != nil {
				return seam.GoalExecutionCaptureReply{}, err
			}
			reply, captureErr := c.Runtime.CaptureGoalExecution(ctx, request)
			return reply, errors.Join(captureErr, c.home.Jobs.Write(saved))
		}
	}
	return c.Runtime.CaptureGoalExecution(ctx, request)
}

func (c *childWitnessCapture) failLinkWrite(ctx context.Context, request seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	path, err := c.home.Files.Path(jobfiles.KindFolder(goals.KindGoal) + "/" + string(c.created.GoalID) + goals.HistoryExt)
	if err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = os.Rename(path, path+".saved"); err != nil {
		return seam.GoalExecutionCaptureReply{}, err
	}
	if err = os.Mkdir(path, 0700); err != nil {
		return seam.GoalExecutionCaptureReply{}, errors.Join(err, os.Rename(path+".saved", path))
	}
	reply, captureErr := c.Runtime.CaptureGoalExecution(ctx, request)
	return reply, errors.Join(captureErr, os.Remove(path), os.Rename(path+".saved", path))
}

func checkChildRiskWitness(t *testing.T, ctx context.Context, scenario string, goal *goalruntime.Runtime, conv *conversation.Store, usageStore *usage.Store,
	coord seam.AttachmentCoordinate, query seam.GoalReadQuery, logs *passLog, calls *atomic.Int32, wake, next func() seam.OpaqueID) {
	t.Helper()
	var first seam.OpaqueID
	if scenario == "legacy" {
		page, err := goal.ReadGoal(ctx, query)
		witnessOK(t, err)
		caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: query.PrincipalID, DirectHumanRequest: true}
		cmd := seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, GoalID: query.GoalID, GoalRevision: page.Goals[0].Revision,
			Action: seam.GoalPause, CommandID: "pause-legacy"}
		paused, err := goal.ApplyGoal(ctx, cmd, caller)
		witnessOK(t, err)
		first = wake()
		awaitChildWitnessLog(t, ctx, logs, "notice=shown")
		if item, _ := conv.ReadInboxItem(first); item.State != seam.InboxStatePending || calls.Load() != 0 {
			t.Fatalf("legacy child wake was not held before resuming: state=%s handoffs=%d", item.State, calls.Load())
		}
		cmd.Action, cmd.CommandID, cmd.GoalRevision = seam.GoalResume, "resume-legacy", paused.Revision
		_, err = goal.ApplyGoal(ctx, cmd, caller)
		witnessOK(t, err)
	} else {
		first = wake()
	}
	if scenario == "budget_before" {
		checkChildBudgetHeld(t, ctx, goal, conv, coord, query, logs, first)
		if calls.Load() != 0 {
			t.Fatalf("budget exhausted before dispatch but provider received %d wakes", calls.Load())
		}
		t.Logf("before_dispatch measured 22 tokens and held %s with zero provider handoffs", first)
		return
	}
	op := next()
	attempts, err := usageStore.AttemptsByOperation(ctx, op)
	witnessOK(t, err)
	page, err := goal.ReadGoal(ctx, query)
	witnessOK(t, err)
	view := page.Goals[0]
	item, _ := conv.ReadInboxItem(first)
	if len(attempts) != 1 || item.State != seam.InboxStateDelivered || calls.Load() != 1 {
		t.Fatalf("wake %s state=%s attempts=%d handoffs=%d", first, item.State, len(attempts), calls.Load())
	}
	attempt := attempts[0].Attribution.AttemptID
	if scenario == "pause_race" || scenario == "read_race" {
		if !slices.Contains(view.UnallocatedUsageAttemptIDs, attempt) {
			t.Fatalf("operation %s sent without a durable unallocated mark for %s", op, attempt)
		}
		awaitChildWitnessLog(t, ctx, logs, "message: woken child capture requires unallocated usage")
		t.Logf("%s sent %s only after durable unallocated marker %s", scenario, op, attempt)
		return
	}
	if !slices.Contains(view.UsageAttemptIDs, attempt) || view.Accounting.Counters.TotalTokens == nil || *view.Accounting.Counters.TotalTokens != 33 {
		t.Fatalf("wake %s was not counted against parent goal %s", op, query.GoalID)
	}
	switch scenario {
	case "legacy", "legacy_archived", "save_retry":
		source := "source=saved_child_assignment"
		if scenario == "legacy_archived" {
			source = "source=retained_child_assignment"
		}
		awaitChildWitnessLog(t, ctx, logs, source)
		if scenario == "save_retry" {
			awaitChildWitnessLog(t, ctx, logs, "goal child conversation not recorded")
		}
		t.Logf("%s recovered durable assignment on first wake %s and counted 11 tokens (22 -> 33)", scenario, op)
	case "budget_after":
		if view.State != seam.GoalBudgetExhausted {
			t.Fatalf("child crossed budget at turn end but goal state was %s", view.State)
		}
		nextItem := wake()
		checkChildBudgetHeld(t, ctx, goal, conv, coord, query, logs, nextItem)
		if calls.Load() != 1 {
			t.Fatalf("second wake reached provider after the first used the budget")
		}
		t.Logf("turn_end measured 33 tokens after %s and held %s with an out-of-budget child notice", op, nextItem)
	}
}

func checkChildBudgetHeld(t *testing.T, ctx context.Context, goal *goalruntime.Runtime, conv *conversation.Store,
	coord seam.AttachmentCoordinate, query seam.GoalReadQuery, logs *passLog, itemID seam.OpaqueID) {
	t.Helper()
	awaitChildWitnessLog(t, ctx, logs, "state=budget_exhausted")
	awaitChildWitnessLog(t, ctx, logs, "notice=shown")
	item, ok := conv.ReadInboxItem(itemID)
	for ok && item.State == "preparing" {
		select {
		case <-ctx.Done():
			t.Fatalf("budget hold left the inbox claim unsettled: %v", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
		item, ok = conv.ReadInboxItem(itemID)
	}
	page, err := goal.ReadGoal(ctx, query)
	witnessOK(t, err)
	notices, err := conv.ListConversationNotices(ctx, coord)
	witnessOK(t, err)
	if !ok || item.State != seam.InboxStatePending || page.Goals[0].State != seam.GoalBudgetExhausted ||
		!slices.ContainsFunc(notices, func(n seam.ConversationNotice) bool {
			return n.Message == seam.GoalChildHeldMessage(seam.GoalBudgetExhausted)
		}) {
		t.Fatalf("budget hold state=%s item=%s notices=%+v", page.Goals[0].State, item.State, notices)
	}
}
