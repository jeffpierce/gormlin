package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type storedWorkDecision struct{ Decision seam.WorkAdmissionDecision }

func readWorkDecision(_ context.Context, origin, command seam.OpaqueID) (storedWorkDecision, error) {
	work.mu.Lock()
	_, known := work.origins[origin]
	decision, found := work.decisions[workDecisionKey{origin, command}]
	work.mu.Unlock()
	if !known || !found {
		return storedWorkDecision{}, conversationMissing("work_decision_missing")
	}
	return storedWorkDecision{Decision: decision}, nil
}

func isWorkDecisionMissing(err error) bool {
	var t seam.TypedError
	return errors.As(err, &t) && t.UnderlyingCause.Type == "work_decision_missing"
}

func (w *WorkDispatch) checkedDecision(ctx context.Context) (*seam.WorkAdmissionDecision, error) {
	stored, err := readWorkDecision(ctx, w.command.WorkOriginID, w.command.CommandID)
	if err != nil {
		if isWorkDecisionMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	d := stored.Decision
	if err = w.valid(); err != nil {
		return nil, err
	}
	// The decision saved for this origin and command id is the answer; the
	// retry's request is not compared with the one that was decided.
	return &d, nil
}

func (w *WorkDispatch) replayDecision(ctx context.Context) (*seam.Accepted, error) {
	d, err := w.checkedDecision(ctx)
	if err != nil || d == nil {
		return nil, err
	}
	w.store.log.Info("conversation.work.decision_replayed", "module", "conversation", "work_origin_id", d.WorkOriginID, "command_id", d.Command.CommandID, "decision_id", d.DecisionID, "receipt_id", d.ReceiptID, "operation_id", d.Observation.OperationID, "outcome", d.Outcome)
	return &d.Observation, nil
}

func (s *Store) ReadWorkAdmissionDecision(ctx context.Context, producer *WorkProducer, origin, command seam.OpaqueID) (seam.WorkAdmissionDecision, error) {
	if err := producer.validFor(s); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	if !boundedIdentity(string(origin), 512) || !boundedIdentity(string(command), 512) {
		return seam.WorkAdmissionDecision{}, admissionProtocol("decision_identity", "The decision coordinates are invalid.")
	}
	if _, err := loadOriginForIdentity(ctx, producer.identity, origin); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	stored, err := readWorkDecision(ctx, origin, command)
	if isWorkDecisionMissing(err) {
		decision, coldErr := s.readRetainedWorkDecision(ctx, producer, origin, command)
		if coldErr != nil {
			return seam.WorkAdmissionDecision{}, coldErr
		}
		if err = producer.validFor(s); err != nil {
			return seam.WorkAdmissionDecision{}, err
		}
		return decision, nil
	}
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	if err = producer.validFor(s); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	return stored.Decision, nil
}
