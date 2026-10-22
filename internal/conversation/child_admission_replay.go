package conversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReplayChildAdmission reads an already admitted command before refreshing its
// runtime metadata. A receipt is immutable; inventory/configuration advances do
// not turn the same stable selected target and input into a different command.
func (s *Store) ReplayChildAdmission(ctx context.Context, producer *WorkProducer, input seam.ChildCreateCommand) (*seam.ChildAdmission, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	if !boundedIdentity(string(input.CommandID), 512) {
		return nil, admissionProtocol("command_identity", "The child command identity is invalid.")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return nil, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var command, result, digest string
	err = tx.QueryRow(ctx, `SELECT accepted_command_json,result_json,request_digest FROM work_origins
	 WHERE producer_key=? AND command_id=? AND origin_kind='child'`, key, input.CommandID).Scan(&command, &result, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prior, err := replayChildAdmission(command, result, digest, input, producer.identity)
	if err != nil {
		return nil, err
	}
	var enrolled int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM work_execution_enrollments WHERE work_origin_id=? AND producer_key=?`, prior.WorkOriginID, key).Scan(&enrolled); err != nil {
		return nil, err
	}
	if enrolled == 0 {
		return nil, nil // The transactional admission path must finish enrollment.
	}
	if _, err = s.readExecutionEnrollment(ctx, tx, key, prior.WorkOriginID); err != nil {
		return nil, err
	}
	if err == nil && s.log != nil {
		s.log.Info("conversation: child admission replayed", "module", "conversation", "receipt", true,
			"work_origin_id", prior.WorkOriginID, "command_id", prior.CommandID,
			"operation_id", prior.OperationID, "config_revision", prior.ConfigRevision,
			"new_child_created", false)
	}
	return prior, err
}

func replayChildAdmission(command, result, digest string, input seam.ChildCreateCommand, producer seam.WorkProducerIdentity) (*seam.ChildAdmission, error) {
	if len(command) > seam.MaxWorkCommandBytes || len(result) > maxJournalPayload {
		return nil, admissionProtocol("receipt_bounds", "The saved child admission exceeds its bound.")
	}
	var saved canonicalChildCommand
	if json.Unmarshal([]byte(command), &saved) != nil {
		return nil, admissionProtocol("receipt_corrupt", "The saved child command cannot be decoded.")
	}
	previous := saved.toCommand()
	_, canonical, actualDigest, err := canonicalizeChildCommand(previous)
	if err != nil || actualDigest != digest || string(canonical) != command {
		return nil, admissionProtocol("receipt_corrupt", "The saved child command is inconsistent.")
	}
	if !sameChildAdmissionIntent(previous, input) {
		return nil, admissionConflict("command_changed", "This producer command identity already has a different request.")
	}
	var out seam.ChildAdmission
	if json.Unmarshal([]byte(result), &out) != nil || out.SchemaVersion != seam.ChildAdmissionSchema ||
		out.CommandID != previous.CommandID || out.Producer != producer || out.WorkOriginID == "" ||
		!seam.EqualRouteModelCoordinates(out.RouteModel, previous.RouteModel) {
		return nil, admissionProtocol("receipt_corrupt", "The saved child admission receipt is inconsistent.")
	}
	return &out, nil
}

func sameChildAdmissionIntent(previous, current seam.ChildCreateCommand) bool {
	if previous.RouteModel != nil && current.RouteModel != nil &&
		seam.SameRouteModelSelection(previous.RouteModel.RouteModelIntent, current.RouteModel.RouteModelIntent) {
		current.RouteModel = previous.RouteModel
		current.ExpectedConfigRevision = previous.ExpectedConfigRevision
	}
	left, leftErr := json.Marshal(canonicalChildCommandFrom(previous))
	right, rightErr := json.Marshal(canonicalChildCommandFrom(current))
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}
