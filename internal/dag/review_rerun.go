package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func reviewRerunSource(run *runDoc, task *taskDoc) (*attemptDoc, error) {
	source := run.currentAttempt(task)
	if task.State != "held" || task.Reason != "review_no_verdict" || task.Spec.Reviews == "" ||
		source == nil || source.State != "completed" || source.Verdict != nil || source.AdmissionPending != nil {
		return nil, held("retry_source_changed", "The reviewer no longer holds without a verdict.")
	}
	return source, nil
}

func (s *Store) queueReviewerRerun(ctx context.Context, cmd seam.DAGTaskCommand, by ruler, out seam.DAGMutation) (seam.DAGMutation, error) {
	if cmd.RetryChoice != "rerun" {
		return out, invalid("retry_choice", "Choose \"rerun\" to run the reviewer again.")
	}
	err := s.admissionMutate(ctx, cmd.RunID, func(run *runDoc) error {
		if err := qualifyRunPrincipal(run.Principal, cmd.Endpoint.PrincipalID); err != nil {
			return err
		}
		out.Revision = run.Revision
		task, _, _, _, err := s.reviewTarget(run, cmd)
		if err != nil {
			return err
		}
		source, err := reviewRerunSource(run, task)
		if err != nil {
			return err
		}
		stop, _ := lastStop(run)
		if run.StopRequested {
			reopen := runReopenFrom(ctx)
			if reopen == nil || reopen.stopSequence != stop {
				return held("run_stop_requested", "The run was stopped again before the reviewer rerun was saved.")
			}
		}
		ruledAt := now()
		queued := &queuedRetryDoc{CommandID: cmd.CommandID, SourceAttemptID: source.ID, AttemptID: seam.NewOpaqueID(),
			ChildCommandID: seam.NewOpaqueID(), By: by, ReviewerRerun: true, StopSequence: stop, QueuedAt: ruledAt}
		task.ReviewContext = &reviewContextDoc{Ruling: by.Reason, Actor: rulerLabel(by.Actor), RuledAt: ruledAt}
		run.StopSequence = stop
		task.QueuedRetry = queued
		refreshRunState(run)
		run.touch()
		out.AttemptID, out.Revision, out.Disposition = queued.AttemptID, run.Revision, reasonRetryQueued
		row := run.appendLog(reasonRetryQueued, string(task.ID), string(queued.AttemptID), "reviewer run again", "")
		row.CommandID, row.ReceiptID = string(cmd.CommandID), string(out.ReceiptID)
		attachControlReplayMarker(ctx, run, out)
		return nil
	})
	return out, err
}
