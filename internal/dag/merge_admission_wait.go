package dag

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const causeMergeInputsRecurred = "merge_conflict_inputs_recurred"

const mergeAdmissionWedgeAfter = 5 * time.Minute

// recordMergeAdmissionWait saves, on a task whose resolved merge hold was refused at admission because its
// inputs came back current (supersedeForAdmission), why it is not running yet. The stored state stays
// "ready": a resolved hold must read ready (currentMergeConflict) for the backoff retry to admit it. The
// reason makes status show the task waiting, with the hold id and cause, instead of ready.
// The first observation and the bound crossing are the only added writes.
// A new conflict gets a new record, so sibling activity never resets this
// clock and a different hold cannot inherit the old hold's alert.
func (s *Store) recordMergeAdmissionWait(ctx context.Context, runID, taskID seam.OpaqueID, holdID string) (time.Duration, bool, error) {
	reason := causeMergeInputsRecurred + ": merge hold " + holdID + " is resolved, but a predecessor ref moved during admission and moved back; the task waits and admission is retried at backoff"
	now := time.Now().UTC()
	var elapsed time.Duration
	wedged := false
	err := s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if r.StopRequested || t == nil || t.State != "ready" || t.Current != "" || t.MergeConflict == nil || t.MergeConflict.ID != holdID || t.MergeConflict.Resolution == nil {
			return errNoChange
		}
		wait := t.MergeConflict
		if t.Reason != reason || parseTime(wait.AdmissionWaitSince).IsZero() {
			wait.AdmissionWaitSince, wait.AdmissionWaitWedged = now.Format(time.RFC3339Nano), false
			if t.Reason != reason {
				t.Reason = reason
				r.appendLog("task_admission_waiting", string(taskID), "", reason, "")
			}
		} else {
			elapsed = now.Sub(parseTime(wait.AdmissionWaitSince))
			if elapsed < mergeAdmissionWedgeAfter || wait.AdmissionWaitWedged {
				return errNoChange
			}
			wait.AdmissionWaitWedged, wedged = true, true
		}
		r.touch()
		return nil
	})
	return elapsed, wedged && err == nil, err
}

// mergeAdmissionWaiting reports a ready task that recordMergeAdmissionWait marked and that still has the
// resolved hold it names; status shows it pending with that reason.
func mergeAdmissionWaiting(t *taskDoc) bool {
	return t.State == "ready" && t.Current == "" && t.MergeConflict != nil && t.MergeConflict.Resolution != nil &&
		strings.HasPrefix(t.Reason, causeMergeInputsRecurred+": merge hold "+t.MergeConflict.ID+" ")
}
