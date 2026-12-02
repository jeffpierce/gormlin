package dag

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A child admission cut short because the run was stopped or the attempt was
// cancelled is a requested cancel, not a failure: its retained child is
// settled by the next recovery pass (its exact cancellation is queued; no
// fresh admission is made). It is an INFO receipt naming the request. Any
// other incomplete admission keeps its ERROR: its child may be retained with
// no way to confirm it.

// admissionStopRequested reads whether the run's stop or the attempt's cancel
// was requested, and which.
func (s *Store) admissionStopRequested(ctx context.Context, runID, attemptID seam.OpaqueID) string {
	requested := ""
	_ = s.admissionRead(ctx, runID, func(r *runDoc) error {
		_, a := r.attempt(attemptID)
		switch {
		case r.StopRequested:
			requested = "run_stop_requested"
		case a != nil && a.CancelRequested:
			requested = "attempt_cancel_requested"
		}
		return nil
	})
	return requested
}

// cancelClassAdmissionError reports an admission error that is what a stop
// or cancel produces: a cancellation, or the activation fence's
// admission_stopped hold.
func cancelClassAdmissionError(err error) bool {
	if errors.Is(err, context.Canceled) {
		return true
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		return false
	}
	return typed.Code == seam.CodeCancelled || (typed.Code == seam.CodeDAGHeld && typed.UnderlyingCause.Type == "admission_stopped")
}

// noteAdmissionIncomplete logs a child admission that returned an error.
func (s *Store) noteAdmissionIncomplete(ctx context.Context, runID, taskID, attemptID seam.OpaqueID, origin seam.OpaqueID, err error) {
	log := s.admissionLogger(ctx)
	if requested := s.admissionStopRequested(ctx, runID, attemptID); requested != "" && cancelClassAdmissionError(err) {
		log.Info("DAG child admission stopped by a requested cancel", "module", "dag", "receipt", true, "run_id", runID, "task_id", taskID,
			"attempt_id", attemptID, "work_origin_id", origin, "cancel_requested_by", "dag_run:"+string(runID), "cancel_via", requested,
			"cause", diagnosticCause(err), "effect", "the retained child's exact cancellation is settled by the next recovery pass; no fresh admission")
		return
	}
	log.Error("DAG child admission incomplete", "module", "dag", "run_id", runID, "task_id", taskID, "attempt_id", attemptID,
		"work_origin_id", origin, "cause", diagnosticCause(err), "effect", "retained assignment awaits exact cancellation; no fresh admission")
}

// noteAdmissionRecovered logs a recovered incomplete admission: an INFO
// receipt when a stop or cancel was requested (the normal end of that
// request), a WARN otherwise (an admission that never confirmed, such as one
// cut off by a crash).
func noteAdmissionRecovered(log *slog.Logger, run *runDoc, a *attemptDoc) {
	attrs := []any{"module", "dag", "run_id", run.RunID, "attempt_id", a.ID, "work_origin_id", a.WorkOriginID,
		"effect", "reservation settled or exact child cancellation queued"}
	if run.StopRequested || a.CancelRequested {
		log.Info("DAG incomplete admission recovered after a requested cancel", append(attrs, "receipt", true,
			"stop_requested", run.StopRequested, "cancel_requested", a.CancelRequested)...)
		return
	}
	log.Warn("DAG incomplete admission recovered", attrs...)
}
