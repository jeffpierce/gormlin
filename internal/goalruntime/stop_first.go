package goalruntime

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopGoal is Stop: act first, record after (gormlin:152). Order:
//
//  1. mark the goal stopping in memory, so the cancelled turns ending cannot start a continuation or
//     block the goal while its file still reads Active;
//  2. cancel the goal's running primary operations, then its children and Jobs runs;
//  3. save the Stopped state and the receipt (the goal store lock is taken here, not before);
//  4. cancel any operation captured between 2 and 3, and write every cancellation observation.
//
// A failed save is logged at WARN and returned: the work is already stopped, the goal still reads its old state.
func (r *Runtime) stopGoal(ctx context.Context, command seam.GoalCommand, caller seam.GoalCommandContext) (seam.GoalReceipt, error) {
	arrived := time.Now()
	goalID, log := command.GoalID, slog.Default()
	if err := goals.ValidateControl(command, caller); err != nil {
		log.Info("goal stop refused", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID, "actor", caller.Actor, "cause", err.Error())
		return seam.GoalReceipt{}, err
	}
	begin, err := r.store.BeginGoalStop(goalID, caller)
	if err != nil {
		log.Info("goal stop refused", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID, "actor", caller.Actor, "cause", err.Error())
		return seam.GoalReceipt{}, err
	}
	defer r.store.EndGoalStop(goalID)
	effectsCtx, releaseEffects := r.stopEffectsContextFor(ctx)
	defer releaseEffects()
	log.Info("goal stop decided", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID, "actor", caller.Actor,
		"operations", len(begin.Operations), "already_stopping", begin.AlreadyStopping, "decision", "cancel running work, then save")

	// 2: effects.
	observed := map[seam.OpaqueID]seam.GoalCancellationObservation{}
	var observations []seam.GoalCancellationObservation
	for _, ref := range begin.Operations {
		o := r.cancelOperation(effectsCtx, goalID, ref.OperationID, caller.PrincipalID)
		observed[ref.OperationID] = o
		observations = append(observations, o)
	}
	log.Info("goal stop operations cancelled", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID,
		"operations", len(observations), "elapsed_ms", time.Since(arrived).Milliseconds())
	var effectErr error
	page, readErr := r.store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goalID, PrincipalID: caller.PrincipalID, Limit: 1})
	if readErr == nil && len(page.Goals) == 1 && caller.Actor == seam.GoalActorPrimaryAgent && page.Goals[0].Target.StandingAgentID != caller.StandingAgentID {
		// BeginGoalStop only saw this process's captured operations; a goal with none running is
		// checked here, before its children and Jobs runs are ended (the save would refuse it anyway).
		log.Info("goal stop refused", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID, "actor", caller.Actor, "cause", "goal_belongs_to_another_agent")
		return seam.GoalReceipt{}, goals.RefuseOtherAgentStop()
	}
	if readErr == nil && len(page.Goals) == 1 {
		caller.ActiveOperations = append(append([]seam.GoalOperationReference(nil), begin.Operations...), page.Goals[0].OperationRefs...)
		caller.ChildOriginRefs = append([]seam.GoalChildOriginReference(nil), page.Goals[0].ChildOriginRefs...)
		effectErr = r.endOutstandingWork(effectsCtx, goalID, caller.PrincipalID, caller.ChildOriginRefs, CauseGoalStopped)
	} else {
		// The goal's own save below answers a goal that does not exist; the operations are cancelled either way.
		log.Warn("goal stop could not read the goal's children", "module", "goals", "goal_id", goalID, "command_id", command.CommandID,
			"cause", errString(readErr, "the goal was not found"), "effect", "running operations were cancelled; children and Jobs runs were not")
		caller.ActiveOperations = append([]seam.GoalOperationReference(nil), begin.Operations...)
	}
	log.Info("goal stop work ended", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID,
		"elapsed_ms", time.Since(arrived).Milliseconds(), "incomplete", effectErr != nil)

	// 3: record.
	saveStarted := time.Now()
	receipt, err := r.store.ApplyGoal(ctx, command, caller)
	if err != nil {
		log.Warn("goal stop save failed", "module", "goals", "goal_id", goalID, "command_id", command.CommandID, "cause", err.Error(),
			"elapsed_ms", time.Since(arrived).Milliseconds(), "effect", "running work was already cancelled; the goal still reads its previous state until Stop is sent again")
		return receipt, errors.Join(err, effectErr)
	}

	// 4: late captures and observations.
	for _, ref := range receipt.OperationRefs {
		if ref.OperationID == "" || ref.Role == "delegated" {
			continue
		}
		if _, done := observed[ref.OperationID]; !done {
			o := r.cancelOperation(effectsCtx, goalID, ref.OperationID, caller.PrincipalID)
			observed[ref.OperationID] = o
			observations = append(observations, o)
		}
	}
	recordErr := r.recordCancellations(effectsCtx, observations)
	log.Info("goal stop finished", "module", "goals", "receipt", true, "goal_id", goalID, "command_id", command.CommandID, "receipt_id", receipt.ReceiptID,
		"state", receipt.State, "operations", len(observations), "save_ms", time.Since(saveStarted).Milliseconds(), "elapsed_ms", time.Since(arrived).Milliseconds(),
		"record_failed", recordErr != nil, "effect_incomplete", effectErr != nil)
	return receipt, errors.Join(effectErr, recordErr)
}

func errString(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	return err.Error()
}
