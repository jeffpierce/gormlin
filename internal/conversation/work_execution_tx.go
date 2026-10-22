package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// enrollWorkExecutionTx persists enrollment on a caller-owned writer. The
// child admission join uses this to close the origin/enrollment crash gap.
func (s *Store) enrollWorkExecutionTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, command seam.WorkExecutionEnroll) (seam.WorkExecutionEnrollment, error) {
	var out seam.WorkExecutionEnrollment
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	digest, body, err := executionEnrollDigest(command)
	if err != nil {
		return out, err
	}
	var frozen struct {
		Action  string                   `json:"action"`
		Command seam.WorkExecutionEnroll `json:"command"`
	}
	if err = json.Unmarshal(body, &frozen); err != nil {
		return out, err
	}
	command = frozen.Command
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	var old string
	err = tx.QueryRow(ctx, `SELECT request_digest FROM work_execution_enrollments WHERE work_origin_id=? AND producer_key=?`, string(command.WorkOriginID), key).Scan(&old)
	if err == nil {
		previous, readErr := s.readExecutionEnrollment(ctx, tx, key, command.WorkOriginID)
		if readErr != nil {
			return out, readErr
		}
		if old != digest && !sameExecutionEnrollmentIntent(previous.Command, command) {
			return out, admissionConflict("execution_enrollment_changed", "This work execution enrollment already has a different request.")
		}
		return previous, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	origin, err := (&WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: command.WorkOriginID}}).loadOrigin(ctx, tx)
	if err != nil {
		return out, err
	}
	if origin.kind != "child" {
		return out, admissionProtocol("wake_uses_inbox", "Wake input does not enroll in the work executor.")
	}
	var originRevision int64
	if err = tx.QueryRow(ctx, "SELECT producer_revision FROM work_origins WHERE work_origin_id=?", command.WorkOriginID).Scan(&originRevision); err != nil {
		return out, err
	}
	if originRevision != command.ProducerRevision {
		return out, producerUnavailable("execution_producer_revision")
	}
	if origin.kind == "child" && command.ParentBinding == nil && command.ParentRouteModel == nil {
		return out, admissionProtocol("execution_parent_binding", "Child execution requires an explicit parent result binding.")
	}
	if origin.kind == "child" && command.ParentBinding != nil && command.ParentRouteModel != nil {
		return out, admissionProtocol("execution_parent_selection", "Child execution cannot have two parent result selections.")
	}

	if err = producer.validator(ctx, tx, producer.identity, command.ProducerRevision); err != nil {
		return out, err
	}
	var principal seam.OpaqueID
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return out, err
	}
	if principal != producer.identity.PrincipalID {
		return out, producerUnavailable("principal_mismatch")
	}
	if err = s.validateWorkSelectionTx(ctx, tx, command.ExpectedConfigRevision, origin.binding, origin.routeModel); err != nil {
		return out, err
	}
	if command.ParentBinding != nil {
		if err = s.validateWorkSelectionTx(ctx, tx, command.ExpectedConfigRevision, *command.ParentBinding, nil); err != nil {
			return out, err
		}
	}
	if command.ParentRouteModel != nil {
		if err = s.validateWorkSelectionTx(ctx, tx, command.ExpectedConfigRevision, seam.WorkBindingIntent{}, command.ParentRouteModel); err != nil {
			return out, err
		}
	}
	var sequence int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0)+1 FROM work_execution_enrollments`).Scan(&sequence); err != nil {
		return out, err
	}
	producerJSON, _ := json.Marshal(producer.identity)
	targetJSON, _ := json.Marshal(origin.target)
	now := time.Now().UTC()
	if _, err = tx.Exec(ctx, `INSERT INTO work_execution_enrollments(work_origin_id,sequence,producer_key,producer_json,origin_kind,target_json,command_json,request_digest,created_at) VALUES(?,?,?,?,?,?,?,?,?)`, command.WorkOriginID, sequence, key, string(producerJSON), origin.kind, string(targetJSON), string(body), digest, now.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	s.log.Debug("conversation.work.execution_enrollment_prepared", "module", "conversation", "work_origin_id", command.WorkOriginID, "sequence", sequence, "origin_kind", origin.kind, "conversation_id", origin.target.ConversationID, "config_revision", command.ExpectedConfigRevision)
	return seam.WorkExecutionEnrollment{SchemaVersion: seam.WorkExecutionSchema, Sequence: sequence, Command: command, Producer: producer.identity, OriginKind: origin.kind, Target: origin.target, RequestDigest: digest, CreatedAt: now}, nil
}
