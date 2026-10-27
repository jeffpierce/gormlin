package conversation

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type storedWorkDecision struct{ Decision seam.WorkAdmissionDecision }

func readWorkDecisionTx(_ context.Context, _ catalogReader, key string, origin, command seam.OpaqueID) (storedWorkDecision, error) {
	work.mu.Lock()
	entry, known := work.origins[origin]
	decision, found := work.decisions[workDecisionKey{origin, command}]
	work.mu.Unlock()
	if !known || entry.key != key || !found {
		return storedWorkDecision{}, conversationMissing("work_decision_missing")
	}
	return storedWorkDecision{Decision: decision}, nil
}

func isWorkDecisionMissing(err error) bool {
	var t seam.TypedError
	return errors.As(err, &t) && t.UnderlyingCause.Type == "work_decision_missing"
}

func (w *WorkDispatch) checkedDecision(ctx context.Context, q catalogReader) (*seam.WorkAdmissionDecision, error) {
	key, err := producerKey(w.producer.identity)
	if err != nil {
		return nil, err
	}
	stored, err := readWorkDecisionTx(ctx, q, key, w.command.WorkOriginID, w.command.CommandID)
	if err != nil {
		if isWorkDecisionMissing(err) {
			return nil, nil
		}
		return nil, err
	}
	d := stored.Decision
	if d.RequestDigest != w.digest || !reflect.DeepEqual(d.Command, w.command) {
		return nil, admissionConflict("decision_changed", "This command already has a different admission decision.")
	}
	origin, err := w.loadOrigin(ctx, q)
	if err != nil {
		return nil, err
	}
	if _, err = w.prepared(origin); err != nil {
		return nil, err
	}
	if err = validateDecisionObservation(d.Command, origin.operationID, d.Observation, d.Outcome); err != nil {
		return nil, err
	}
	if err = w.valid(); err != nil {
		return nil, err
	}
	return &d, nil
}

func (w *WorkDispatch) replayDecision(ctx context.Context, q catalogReader) (*seam.Accepted, error) {
	d, err := w.checkedDecision(ctx, q)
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
	key, err := producerKey(producer.identity)
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	stored, err := readWorkDecisionTx(ctx, nil, key, origin, command)
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	w := &WorkDispatch{store: s, producer: producer, command: stored.Decision.Command, digest: stored.Decision.RequestDigest}
	source, err := w.loadOrigin(ctx, nil)
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	if _, err = w.prepared(source); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	if err = validateDecisionObservation(w.command, source.operationID, stored.Decision.Observation, stored.Decision.Outcome); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	if err = producer.validFor(s); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	return stored.Decision, nil
}
