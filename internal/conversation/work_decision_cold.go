package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRetainedWorkDecision qualifies a cold decision against the exact
// producer, original child and committed lineage before exposing its source.
//
// The lookup reads the retained history pinned at one instant. The
// verification reads it again pinned at an instant after the command
// reservation is held, so a line for this command written before the
// reservation is seen there, and no other owner in this process can write one
// after it. Lines appended to any transcript (another conversation streaming
// its reply, or the child's own later turns) fail neither read. A move,
// replacement, shortening or uncertain write of a pinned transcript fails the
// read that observes it, and of the decision's own transcript between the two
// instants it fails the verification.
func (s *Store) readRetainedWorkDecision(ctx context.Context, producer *WorkProducer, origin, command seam.OpaqueID) (seam.WorkAdmissionDecision, error) {
	var zero seam.WorkAdmissionDecision
	if err := producer.validFor(s); err != nil {
		return zero, err
	}
	actualOrigin, err := loadOriginForIdentity(ctx, producer.identity, origin)
	if err != nil {
		return zero, err
	}
	lookup := ctx
	var lookupPin, verifyPin *workReplayPinHolder
	files, filesErr := s.archiveFiles()
	if filesErr == nil {
		lookup, lookupPin = withWorkReplayPin(ctx, files)
	}
	occurrence, version, err := s.scanRetainedWorkCommand(lookup, command)
	if err != nil {
		return zero, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "work_decision_history", "The retained work decision cannot be verified.")
	}
	if !occurrence.Found || occurrence.Legacy || occurrence.Decision == nil || occurrence.Admission != nil {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_unknown", "The original work decision is unavailable or ambiguous.")
	}
	d := occurrence.Decision.Decision
	if occurrence.Decision.Producer != producer.identity || d.WorkOriginID != origin || d.Command.CommandID != command {
		return zero, admissionConflict("work_decision_producer", "The retained decision belongs to another work origin or producer.")
	}
	w, err := s.NewWorkDispatch(producer, seam.SurfaceEndpoint{}, d.Command)
	if err != nil {
		return zero, err
	}
	claim, err := reserveOwnedCommand(commandOwnerDecision, command, workCommandReservationIdentity(d.Command, producer.identity))
	if err != nil {
		return zero, err
	}
	defer claim.finish(true)
	if claim.existing {
		stored, readErr := w.checkedDecision(ctx)
		if readErr != nil {
			return zero, readErr
		}
		if stored == nil {
			return zero, admissionConflict("work_decision_owner", "The command belongs to another retained action.")
		}
		left, _ := json.Marshal(stored)
		right, _ := json.Marshal(d)
		if string(left) != string(right) {
			return zero, admissionConflict("work_decision_owner", "The retained decision conflicts with its live owner.")
		}
	}
	verify := withCommandClaim(ctx, claim)
	if filesErr == nil {
		verify, verifyPin = withWorkReplayPin(verify, files)
	}
	observation, err := w.retainedWorkReplay(verify, actualOrigin)
	if err != nil {
		return zero, err
	}
	if observation == nil {
		return zero, errors.New("the retained work decision disappeared")
	}
	left, _ := json.Marshal(observation)
	right, _ := json.Marshal(d.Observation)
	if string(left) != string(right) {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_changed", "The retained decision changed during verification.")
	}
	if filesErr != nil {
		return zero, filesErr
	}
	unlock, stable := lockReplayEpoch(lookup, files, version)
	if !stable {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_changed", "The retained decision changed during verification.")
	}
	unlock()
	if !lookupPin.current().keeps(verifyPin.current(), string(occurrence.ConversationID)) {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_changed", "The retained decision changed during verification.")
	}
	return d, nil
}
