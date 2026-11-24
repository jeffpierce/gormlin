package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) runStartupResume(ctx context.Context, candidate goals.CheckInCandidate) error {
	receipt := *candidate.StartupResume
	current, err := r.store.StartupResumeCurrent(ctx, receipt.GoalID, receipt.ReceiptID)
	if err != nil || !current {
		return err
	}
	if r.kickoff == nil {
		return fmt.Errorf("the goal continuation owner is unavailable")
	}
	caller := seam.GoalCommandContext{Actor: receipt.Actor, PrincipalID: candidate.PrincipalID,
		SourceConversationID: receipt.SourceConversation, DirectHumanRequest: true}
	started := time.Now()
	kickoffErr := r.kickoff(ctx, receipt, caller)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch outcome := kickoffErr.(type) {
	case nil:
		logControlEffect(receipt, "started_or_nothing_to_start", "", started)
	case ResumeNotStarted:
		logControlEffect(receipt, "not_started", outcome.Cause, started)
	case resumeStateChanged:
		logControlEffect(receipt, "state_changed", outcome.Error(), started)
	default:
		recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		recordErr := r.store.RecordCommandContinuationFailure(recordCtx, receipt, outcome.Error())
		cancel()
		logControlEffect(receipt, "failed", outcome.Error(), started)
		if recordErr != nil {
			return errors.Join(kickoffErr, recordErr)
		}
	}
	if err := r.store.FinishStartupResume(receipt.GoalID, receipt.ReceiptID); err != nil {
		return errors.Join(kickoffErr, err)
	}
	slog.Default().Info("startup goal resume handled", "module", "goals", "receipt", true, "goal_id", receipt.GoalID,
		"command_id", receipt.CommandID, "receipt_id", receipt.ReceiptID, "elapsed_ms", time.Since(started).Milliseconds())
	return nil
}
