package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reasonAdmissionStopped is why an attempt reserved for a task never got a child: the run was
// stopped while its admission was under way, and the admission failed or was discarded.
const reasonAdmissionStopped = "run_stopped_during_admission"

// unadmittedStoppedAttempts lists the current attempts of a stopped run that were reserved but
// never retained a child: their admission failed or was discarded, so there is no child to
// cancel and no result that will ever settle them.
func unadmittedStoppedAttempts(r *runDoc) []seam.OpaqueID {
	if !r.StopRequested {
		return nil
	}
	var ids []seam.OpaqueID
	for _, t := range r.Tasks {
		a := r.currentAttempt(t)
		if a != nil && a.AdmissionPending != nil && a.Admission == nil && a.WorkOriginID == "" && !terminalAttempt(a.State) &&
			a.QueuedRetryCommandID == "" {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

// settleStoppedUnadmitted cancels every attempt of a stopped run whose admission is over without
// a child, so the run can end. The caller has already seen that no admission of this run is still
// in flight (checkPreparedAdmissionRun). Without this, such an attempt stayed pending, Stop and
// cancel answered already_cancelling, and the run stayed stopping with nothing alive in it.
// It reports whether the run changed.
func (s *Store) settleStoppedUnadmitted(ctx context.Context, run *runDoc) (bool, error) {
	ids := unadmittedStoppedAttempts(run)
	if len(ids) == 0 {
		return false, nil
	}
	runState := ""
	var settled []seam.OpaqueID
	err := s.admissionMutate(ctx, run.RunID, func(r *runDoc) error {
		settled = settled[:0]
		for _, id := range unadmittedStoppedAttempts(r) {
			t, a := r.attempt(id)
			if t == nil || a == nil || t.Current != id {
				continue
			}
			a.State, a.Reason, a.AdmissionPending, a.AdmissionAborted, a.CancelRequested = "cancelled", reasonAdmissionStopped, nil, true, true
			t.State, t.Reason, t.Pending = "cancelled", reasonStoppedBeforeAdmission, nil
			r.appendLog("attempt_cancelled", string(t.ID), string(id), reasonAdmissionStopped, "")
			settled = append(settled, id)
		}
		if len(settled) == 0 {
			return errNoChange
		}
		settleStoppedTasks(r)
		refreshRunState(r)
		runState = r.State
		r.touch()
		return nil
	})
	if err != nil {
		return false, err
	}
	for _, id := range settled {
		task, attempt := run.attempt(id)
		var taskID seam.OpaqueID
		if task != nil {
			taskID = task.ID
		}
		if attempt != nil && attempt.AdmissionPending != nil {
			s.releasePreparedAdmission(ctx, run.RunID, taskID, id, attempt.AdmissionPending.CommandID)
		}
		s.admissionLogger(ctx).Info("DAG attempt cancelled: its admission ended without a child after the run was stopped", "module", "dag", "receipt", true,
			"run_id", run.RunID, "task_id", taskID, "attempt_id", id, "run_state", runState, "cause", reasonAdmissionStopped,
			"effect", "no child was retained, so nothing runs for the attempt; the task is cancelled and the run can end")
	}
	return len(settled) > 0, nil
}

// releasePreparedAdmission frees the process-local record of one exact
// admission (its attempt and command) once the run has settled it: a stopped
// attempt cancelled without a child, a queued retry settled before its child,
// or a retained admission whose recovery write landed. A different attempt or
// command in the task's slot is another admission and is left untouched, so a
// real in-flight effect is never released.
func (s *Store) releasePreparedAdmission(ctx context.Context, runID, taskID, attemptID, commandID seam.OpaqueID) {
	if attemptID == "" || commandID == "" {
		return
	}
	jobs, err := s.jobs()
	if err != nil {
		return
	}
	root, err := jobs.TryAuthorityID(ctx)
	if err != nil {
		return
	}
	key := preparedAdmissionKey{root: root, run: string(runID), task: string(taskID)}
	preparedAdmissions.Lock()
	a := preparedAdmissions.items[key]
	if a == nil || !a.held || a.attempt != string(attemptID) || a.command != string(commandID) {
		preparedAdmissions.Unlock()
		return
	}
	delete(preparedAdmissions.items, key)
	preparedAdmissions.gitBytes -= a.gitBytes
	preparedAdmissions.Unlock()
	a.use.finish()
}
