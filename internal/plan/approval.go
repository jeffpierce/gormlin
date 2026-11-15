package plan

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) saveRecord(ctx context.Context, conversation string, r Record) error {
	line := planLine{ToolCallID: r.ToolCallID, State: string(r.State), At: r.At, Plan: r.Plan, Objective: r.Objective, Steps: r.Steps,
		EditedPlan: r.EditedPlan, EditedObjective: r.EditedObjective, EditedSteps: r.EditedSteps, Reason: r.Reason,
		GoalID: r.GoalID, GoalError: r.GoalError, Replaced: r.Replaced, Approval: r.Approval}
	err := s.facts.Append(ctx, conversation, "plan", line)
	if err == nil {
		return nil
	}
	if reconciler, ok := s.facts.(interface {
		Reconcile(context.Context, string, string, any, error) (bool, error)
	}); ok {
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		written, reconcileErr := reconciler.Reconcile(check, conversation, "plan", line, err)
		if reconcileErr != nil {
			return fmt.Errorf("plan fact durability is uncertain: %w", reconcileErr)
		}
		if written {
			return nil
		}
	}
	return err
}

func (s *Service) resumeApproval(ctx context.Context, in DecideInput, rec *Record, tiers TierSetter, goals GoalMaker) (Decided, error) {
	a := rec.Approval
	if a.GoalID == "" || (!a.TierDone && a.ConfigRevision == nil) {
		return Decided{}, fmt.Errorf("accepted plan recovery data is incomplete; no effects started")
	}
	a.Error, rec.GoalError = "", ""
	fail := func(cause error) (Decided, error) {
		a.Error = cause.Error()
		rec.At = now()
		s.log.Warn("plan approval needs recovery", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "goal_id", a.GoalID, "tier_done", a.TierDone, "cause", cause.Error())
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := s.saveRecord(saveCtx, in.ConversationID, *rec); err != nil {
			return Decided{}, fmt.Errorf("approval accepted; effects may be partial and progress could not be saved (%v): %w", cause, err)
		}
		return Decided{Record: *rec}, nil
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if !a.TierDone {
		if tiers == nil {
			return fail(fmt.Errorf("tier authority is unavailable"))
		}
		var tier *string
		if a.ReturnTier != "" {
			tier = &a.ReturnTier
		}
		if err := tiers.SetConversationTier(ctx, in.ConversationID, tier, *a.ConfigRevision); err != nil {
			return fail(err)
		}
		a.TierDone = true
		if err := s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
			return fail(err)
		}
	}
	if goals == nil {
		return fail(fmt.Errorf("goal authority is unavailable"))
	}
	recovery := a.GoalAttempted && !in.RecreateMissingGoal
	if !a.GoalAttempted {
		a.GoalAttempted = true
		if err := s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
			return fail(err)
		}
	}
	objective, steps, text := rec.Objective, rec.Steps, rec.Plan
	if rec.EditedObjective != "" {
		objective = rec.EditedObjective
	}
	if rec.EditedSteps != nil {
		steps = rec.EditedSteps
	}
	if rec.EditedPlan != "" {
		text = rec.EditedPlan
	}
	progress := func(created GoalCreated) error {
		if created.GoalID != "" {
			rec.GoalID = created.GoalID
		}
		rec.Replaced = append([]seam.ReplacedGoal(nil), created.Replaced...)
		a.SettledPredecessors = append([]string(nil), created.Settled...)
		return s.saveRecord(ctx, in.ConversationID, *rec)
	}
	created, err := goals.CreateGoal(ctx, GoalFromPlan{ConversationID: in.ConversationID, ToolCallID: in.ToolCallID, Objective: objective, Steps: steps, PlanText: text, Approval: a, Recover: recovery, Replaced: rec.Replaced, Progress: progress})
	a.MissingGoal = created.Missing
	if created.GoalID != "" {
		rec.GoalID = created.GoalID
	}
	if created.GoalID != "" {
		rec.Replaced = created.Replaced
		a.SettledPredecessors = created.Settled
	}
	if err != nil {
		rec.GoalError = err.Error()
		return fail(err)
	}
	a.Complete = true
	rec.At = now()
	if err := s.saveRecord(ctx, in.ConversationID, *rec); err != nil {
		a.Complete = false
		return fail(err)
	}
	s.log.Info("plan approval completed", "conversation_id", in.ConversationID, "tool_call_id", in.ToolCallID, "goal_id", rec.GoalID, "replaced", len(rec.Replaced))
	return Decided{Record: *rec, Message: agentMessage(*rec)}, nil
}
