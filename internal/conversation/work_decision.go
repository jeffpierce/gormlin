package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type storedWorkDecision struct{ Decision seam.WorkAdmissionDecision }

type decisionRequest struct {
	Action  string                   `json:"action"`
	Command seam.WorkDispatchCommand `json:"command"`
}

func readWorkDecisionTx(ctx context.Context, q catalogReader, key string, origin, command seam.OpaqueID) (storedWorkDecision, error) {
	var out storedWorkDecision
	var savedCommand seam.OpaqueID
	var req, obs, created, digest, outcome string
	err := q.QueryRow(ctx, `SELECT d.decision_id,d.receipt_id,d.work_origin_id,d.command_id,d.request_digest,d.request_json,d.observation_json,d.outcome,d.created_at FROM work_dispatch_decisions d JOIN work_origins w ON w.work_origin_id=d.work_origin_id WHERE d.work_origin_id=? AND d.command_id=? AND w.producer_key=?`, origin, command, key).Scan(&out.Decision.DecisionID, &out.Decision.ReceiptID, &out.Decision.WorkOriginID, &savedCommand, &digest, &req, &obs, &outcome, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("work_decision_missing")
	}
	if err != nil {
		return out, err
	}
	if len(req) > maxJournalPayload || len(obs) > maxJournalPayload || len(req)+len(obs) > 16<<20 {
		return out, admissionProtocol("decision_bounds", "The saved work decision exceeds its read bound.")
	}
	var wrapper decisionRequest
	if json.Unmarshal([]byte(req), &wrapper) != nil || wrapper.Action != workDispatchAction {
		return out, admissionProtocol("decision_corrupt", "The saved work decision command is invalid.")
	}
	canonical, err := json.Marshal(wrapper)
	if err != nil || string(canonical) != req {
		return out, admissionProtocol("decision_corrupt", "The saved work decision command is not canonical.")
	}
	d := &out.Decision
	d.SchemaVersion = seam.WorkAdmissionDecisionSchema
	d.Command = wrapper.Command
	d.RequestDigest = digest
	actual, err := workDispatchDigest(d.Command)
	if err != nil || actual != digest || d.WorkOriginID != origin || d.Command.WorkOriginID != origin || d.Command.CommandID != command || savedCommand != command {
		return out, admissionProtocol("decision_digest", "The saved work decision identity or digest is invalid.")
	}
	if json.Unmarshal([]byte(obs), &d.Observation) != nil {
		return out, admissionProtocol("decision_corrupt", "The saved refusal observation is invalid.")
	}
	d.Outcome = seam.Outcome(outcome)
	d.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil || d.CreatedAt.IsZero() || !boundedIdentity(string(d.DecisionID), 512) || !boundedIdentity(string(d.ReceiptID), 512) || d.DecisionID == d.ReceiptID || d.DecisionID == d.Observation.OperationID || d.ReceiptID == d.Observation.OperationID {
		return out, admissionProtocol("decision_identity", "The saved decision receipt identity is invalid.")
	}
	return out, nil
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
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	defer tx.Close()
	if err = producer.validFor(s); err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	stored, err := readWorkDecisionTx(ctx, tx, key, origin, command)
	if err != nil {
		return seam.WorkAdmissionDecision{}, err
	}
	w := &WorkDispatch{store: s, producer: producer, command: stored.Decision.Command, digest: stored.Decision.RequestDigest}
	source, err := w.loadOrigin(ctx, tx)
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
