package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childCaptureSettlementError means the source is retained but the job state
// cannot be safely reconciled from the available ordering evidence.
type childCaptureSettlementError struct{ cause string }

func (e childCaptureSettlementError) Error() string { return e.cause }

// captureResultInJob saves a new observation and any safe state transition in
// one replacement. A conflicting state is left intact while the observation
// is retained for explicit reconciliation.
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
		return false, nil, fmt.Errorf("retained child result order changed; retry after reconciliation")
	}
	next := job
	// An admission decision describes an earlier dispatch attempt, not the
	// current child assignment. Keep the assignment's actual state and cause.
	stateKnown := obs.Source.Kind == childSourceAdmission
	if !stateKnown {
		target := jobStateForOutcome(obs.Outcome)
		stateKnown = job.State == target
		if !stateKnown && job.Cause == "" {
			stateKnown = (latest == nil && job.State == jobfiles.StateRunning) || (latest != nil && job.State == jobStateForOutcome(latest.Outcome))
		}
		if stateKnown {
			next.State = target
		}
	}
	rec.Results = append(rec.Results, obs)
	next.Body, err = json.Marshal(rec)
	if err != nil {
		return false, nil, fmt.Errorf("encode child result and state: %w", err)
	}
	next = jobfiles.PrepareActiveReplacement(next)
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
		return false, lease, fmt.Errorf("save child result and state: %w", err)
	}
	if !matched {
		lease.finishDetached()
		return false, nil, journalError(seam.CodeRouteUnavailable, "child_result_job_changed", "The child assignment changed during result capture; retry.")
	}
	return stateKnown, lease, nil
}

// checkCapturedResultSettlement never rewrites job state on an exact replay.
// An older result is historical; a latest result with a conflicting current
// state needs reconciliation because later control may have changed the job.
func (s *Store) checkCapturedResultSettlement(obs seam.ChildResultObservation) error {
	childJobMu.Lock()
	defer childJobMu.Unlock()
	job, _, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if err != nil {
		return fmt.Errorf("read child result settlement: %w", err)
	}
	_, latest, found, err := captureSettlementEvidence(job, obs)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("the exact captured child result is no longer retained")
	}
	// An admission decision is a historical dispatch observation, not a claim
	// that the current child assignment has the same terminal state. Its
	// authoritative source is requalified by the capture/read/publish caller.
	if obs.Source.Kind == childSourceAdmission {
		return nil
	}
	if latest.ResultID != obs.ResultID || job.State == jobStateForOutcome(obs.Outcome) {
		return nil
	}
	return childCaptureSettlementError{cause: "The child result is saved, but a later or incomplete job state needs reconciliation; retry after reviewing the child job."}
}

// captureSettlementEvidence validates result identity and sequence inside one
// retained envelope. Sequence orders captured observations, not later Stops.
func captureSettlementEvidence(job jobfiles.Job, expected seam.ChildResultObservation) (childOriginRecord, *seam.ChildResultObservation, bool, error) {
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID != expected.ChildWorkOriginID ||
		rec.Admission.Producer != expected.Producer || rec.Admission.Child != expected.Child || rec.Admission.Destination != expected.Parent {
		return rec, nil, false, fmt.Errorf("retained child assignment identity changed")
	}
	ids, sequences, sources := map[seam.OpaqueID]bool{}, map[int64]bool{}, map[string]bool{}
	var latest *seam.ChildResultObservation
	found := false
	for i := range rec.Results {
		obs := &rec.Results[i]
		key := obs.Source.Kind + "\x00" + string(obs.Source.ReceiptID)
		if obs.SchemaVersion != seam.ChildResultSchema || obs.ResultID == "" || obs.ReceiptID == "" || obs.ResultSequence < 1 ||
			obs.ChildWorkOriginID != expected.ChildWorkOriginID || obs.Producer != expected.Producer || obs.Child != expected.Child || obs.Parent != expected.Parent ||
			!validChildOutcome(obs.Outcome) || validateChildResultSource(obs.Source) != nil || ids[obs.ResultID] || sequences[obs.ResultSequence] || sources[key] {
			return rec, nil, false, fmt.Errorf("retained child results have inconsistent identity or ordering")
		}
		ids[obs.ResultID], sequences[obs.ResultSequence], sources[key] = true, true, true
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
