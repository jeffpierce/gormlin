package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// captureResultInJob saves a new observation and any safe state transition in
// one replacement. A job state that later control already changed is left as it
// is; the observation is saved either way. If the replacement fails after it
// reached storage, the observation is kept in memory and the same record is
// written again in the background (persistChildResultLater).
func (s *Store) captureResultInJob(ctx context.Context, root string, producer seam.WorkProducerIdentity, command seam.ChildResultCaptureCommand, obs seam.ChildResultObservation, hold *pendingCaptureHold) (known bool, lease *childCapturePendingLease, resultErr error) {
	if hold == nil || hold.pin == nil || !s.homes.Jobs.SameAuthority(hold.store) {
		return false, nil, pendingCaptureConflict()
	}
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	var notify func()
	defer func() {
		if notify != nil {
			finishAfterStateNotifications(ctx, notify)
		}
	}()
	// Read before childJobMu so the admission locks are never taken under it.
	// An admission that starts after this read and before the write below is
	// settled by its own captured result (captureNextJob).
	invocationLive := workInvocationPresent(obs.ChildWorkOriginID)
	childJobMu.Lock()
	defer childJobMu.Unlock()
	job, archived, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if err != nil {
		return false, nil, fmt.Errorf("read child assignment for result: %w", err)
	}
	if archived {
		return false, nil, admissionConflict("child_archived_recovery", "The child assignment is archived. Unarchive it before capturing a new result.")
	}
	rec, latest, _, err := captureSettlementEvidence(job, obs)
	if err != nil {
		return false, nil, err
	}
	if latest != nil && latest.ResultSequence >= obs.ResultSequence {
		return false, nil, fmt.Errorf("retained child result order changed; retry")
	}
	next, stateKnown, err := captureNextJob(job, rec, latest, obs, invocationLive)
	if err != nil {
		return false, nil, err
	}
	lease, err = reservePendingChildCapture(root, producer, command, obs, job, next, stateKnown, hold)
	if err != nil {
		return false, nil, err
	}
	defer func() {
		if value := recover(); value != nil {
			lease.release()
			panic(value)
		}
		if resultErr != nil {
			lease.release()
		}
	}()
	matched, attempted, err := s.homes.Jobs.ReplaceActiveIfUnchangedPinned(ctx, job, next, hold.pin, &notify)
	if err != nil {
		if !attempted {
			lease.finishDetached()
			return false, nil, err
		}
		// The file holds the old or the new bytes; this process knows the result it
		// meant to save. Capture succeeds from memory and the job file catches up.
		if s.log != nil {
			s.log.Warn("conversation.child.result_write_failed", "module", "conversation", "result_id", safeLogID(obs.ResultID),
				"child_origin_id", safeLogID(obs.ChildWorkOriginID), "cause", err.Error(),
				"effect", "result kept in memory and captured; the job file write is retried in the background")
		}
		s.persistChildResultLater(obs)
		lease.finishDetached()
		return stateKnown, lease, nil
	}
	if !matched {
		lease.finishDetached()
		return false, nil, journalError(seam.CodeRouteUnavailable, "child_result_job_changed", "The child assignment changed during result capture; retry.")
	}
	return stateKnown, lease, nil
}

// captureNextJob builds the replacement that adds obs to the child's job file.
// It sets the job state to the result's outcome only when the file still shows
// the state that outcome follows from (a job that later control already stopped
// keeps its state) and obs is the newest result. rec and latest come from
// captureSettlementEvidence(job, obs). invocationLive reports whether a work
// invocation of this origin is admitted or being admitted.
func captureNextJob(job jobfiles.Job, rec childOriginRecord, latest *seam.ChildResultObservation, obs seam.ChildResultObservation, invocationLive bool) (jobfiles.Job, bool, error) {
	next := job
	// An admission decision describes an earlier dispatch attempt, not the
	// current child assignment. Keep the assignment's actual state and cause,
	// with one exception: a failed admission of an assignment that never ran.
	stateKnown := obs.Source.Kind == childSourceAdmission
	if stateKnown && admissionEndsUnstartedChild(job, rec, obs, invocationLive) {
		next.State = jobfiles.StateFailed
	}
	if !stateKnown {
		target := jobStateForOutcome(obs.Outcome)
		stateKnown = job.State == target
		if !stateKnown && job.Cause == "" {
			stateKnown = (latest == nil && job.State == jobfiles.StateRunning) || (latest != nil && job.State == jobStateForOutcome(latest.Outcome))
		}
		if stateKnown && (latest == nil || obs.ResultSequence > latest.ResultSequence) {
			next.State = target
		}
	}
	rec.Results = append(rec.Results, obs)
	body, err := json.Marshal(rec)
	if err != nil {
		return jobfiles.Job{}, false, fmt.Errorf("encode child result and state: %w", err)
	}
	next.Body = body
	return jobfiles.PrepareActiveReplacement(next), stateKnown, nil
}

// admissionEndsUnstartedChild reports whether a failed admission decision
// ends its child assignment. It does when the assignment is still running
// with no Stop cause, no invocation is live, and no earlier result set its
// state: nothing of the child ever ran, so nothing is left to finish. Without
// this the job stays running forever (2026-12-08: DAG tasks refused with
// operator_grant_missing could not be retried, ERR-DAG-HELD retry_attempt_live,
// because the retry check waits for the child job to end). Cause stays empty,
// so a later dispatch that is admitted after all still sets the state from
// its own result (the latest result is this failure, which matches).
func admissionEndsUnstartedChild(job jobfiles.Job, rec childOriginRecord, obs seam.ChildResultObservation, invocationLive bool) bool {
	return obs.Source.Kind == childSourceAdmission && obs.Outcome == seam.OutcomeFailed && job.State == jobfiles.StateRunning &&
		job.Cause == "" && !invocationLive && latestStateResult(rec.Results) == nil
}

// checkCapturedResultSettlement answers an exact replay from memory. A result
// the job file does not hold yet is written again in the background; a job
// state that later control changed is not this result's business.
func (s *Store) checkCapturedResultSettlement(obs seam.ChildResultObservation) error {
	childJobMu.Lock()
	job, _, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	childJobMu.Unlock()
	if err != nil {
		return fmt.Errorf("read child result settlement: %w", err)
	}
	_, _, found, err := captureSettlementEvidence(job, obs)
	if err != nil {
		return err
	}
	if !found {
		s.persistChildResultLater(obs)
	}
	return nil
}

// captureSettlementEvidence validates result identity and sequence inside one
// retained envelope. Sequence orders captured observations, not later Stops.
// A result written twice is read as one row (collapseResultRows), and the
// returned record is what a capture writes back.
func captureSettlementEvidence(job jobfiles.Job, expected seam.ChildResultObservation) (childOriginRecord, *seam.ChildResultObservation, bool, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID != expected.ChildWorkOriginID ||
		rec.Admission.Producer != expected.Producer || rec.Admission.Child != expected.Child || rec.Admission.Destination != expected.Parent {
		return rec, nil, false, fmt.Errorf("retained child assignment identity changed")
	}
	rec.collapseResultRows()
	sequences, sources := map[int64]bool{}, map[string]bool{}
	var latest *seam.ChildResultObservation
	found := false
	for i := range rec.Results {
		obs := &rec.Results[i]
		key := obs.Source.Kind + "\x00" + string(obs.Source.ReceiptID)
		if obs.SchemaVersion != seam.ChildResultSchema || obs.ResultID == "" || obs.ReceiptID == "" || obs.ResultSequence < 1 ||
			obs.ChildWorkOriginID != expected.ChildWorkOriginID || obs.Producer != expected.Producer || obs.Child != expected.Child || obs.Parent != expected.Parent ||
			!validChildOutcome(obs.Outcome) || validateChildResultSource(obs.Source) != nil || sequences[obs.ResultSequence] || sources[key] {
			return rec, nil, false, fmt.Errorf("retained child results have inconsistent identity or ordering")
		}
		sequences[obs.ResultSequence], sources[key] = true, true
		if latest == nil || obs.ResultSequence > latest.ResultSequence {
			latest = obs
		}
		if obs.ResultID == expected.ResultID {
			want, wantErr := json.Marshal(expected)
			got, gotErr := json.Marshal(*obs)
			if wantErr != nil || gotErr != nil || !bytes.Equal(want, got) {
				return rec, nil, false, fmt.Errorf("the retained child result differs from its captured identity")
			}
			found = true
		}
		if obs.Source.Kind == expected.Source.Kind && obs.Source.ReceiptID == expected.Source.ReceiptID && obs.ResultID != expected.ResultID {
			return rec, nil, false, fmt.Errorf("the child result source already has another retained identity")
		}
	}
	return rec, latest, found, nil
}
