package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readRetainedWorkDecision qualifies a cold decision against the exact
// producer, original child and committed lineage before exposing its source.
func (s *Store) readRetainedWorkDecision(ctx context.Context, producer *WorkProducer, origin, command seam.OpaqueID) (seam.WorkAdmissionDecision, error) {
	var zero seam.WorkAdmissionDecision
	if err := producer.validFor(s); err != nil {
		return zero, err
	}
	actualOrigin, err := loadOriginForIdentity(ctx, producer.identity, origin)
	if err != nil {
		return zero, err
	}
	occurrence, version, err := s.scanRetainedWorkCommand(ctx, command)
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
	observation, err := w.retainedWorkReplay(withCommandClaim(ctx, claim), actualOrigin)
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
	files, err := s.archiveFiles()
	if err != nil {
		return zero, err
	}
	unlock, stable := lockReplayEpoch(ctx, files, version)
	if !stable {
		return zero, journalError(seam.CodeRouteUnavailable, "work_decision_history_changed", "The retained decision changed during verification.")
	}
	unlock()
	return d, nil
}
