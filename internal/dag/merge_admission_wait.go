package dag

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const causeMergeInputsRecurred = "merge_conflict_inputs_recurred"

// recordMergeAdmissionWait saves, on a task whose resolved merge hold was refused at admission because its
// inputs came back current (supersedeForAdmission), why it is not running yet. The stored state stays
// "ready": a resolved hold must read ready (currentMergeConflict) for the backoff retry to admit it. The
// reason makes status show the task waiting, with the hold id and cause, instead of ready.
func (s *Store) recordMergeAdmissionWait(ctx context.Context, runID, taskID seam.OpaqueID, holdID string) error {
	reason := causeMergeInputsRecurred + ": merge hold " + holdID + " is resolved, but a predecessor ref moved during admission and moved back; the task waits and admission is retried at backoff"
	return s.admissionMutate(ctx, runID, func(r *runDoc) error {
		t := r.task(taskID)
		if t == nil || t.State != "ready" || t.Current != "" || t.MergeConflict == nil || t.MergeConflict.ID != holdID || t.MergeConflict.Resolution == nil || t.Reason == reason {
			return errNoChange
		}
		t.Reason = reason
		r.appendLog("task_admission_waiting", string(taskID), "", reason, "")
		r.touch()
		return nil
	})
}

// mergeAdmissionWaiting reports a ready task that recordMergeAdmissionWait marked and that still has the
// resolved hold it names; status shows it pending with that reason.
func mergeAdmissionWaiting(t *taskDoc) bool {
	return t.State == "ready" && t.Current == "" && t.MergeConflict != nil && t.MergeConflict.Resolution != nil &&
		strings.HasPrefix(t.Reason, causeMergeInputsRecurred+": merge hold "+t.MergeConflict.ID+" ")
}
