package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildAdmission reads the immutable accepted result through the same
// opaque producer scope. It intentionally does not validate current resource,
// parent head, config, or attachment liveness.
func (s *Store) ReadChildAdmission(ctx context.Context, producer *WorkProducer, originID seam.OpaqueID) (out seam.ChildAdmission, err error) {
	defer func() {
		if err != nil && s != nil && s.log != nil {
			s.log.Warn("conversation: child admission read refused", "module", "conversation", "work_origin_id", safeLogID(originID),
				"code", admissionErrorCode(err), "cause_type", admissionErrorCause(err), "outcome", "refused")
		}
	}()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if originID == "" || len(originID) > 512 {
		return out, admissionProtocol("origin_id_shape", "The work origin identity is invalid.")
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, admissionProtocol("identity_digest", "The producer identity could not be read.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	var resultJSON, originKind string
	err = tx.QueryRow(ctx, `SELECT result_json,origin_kind FROM work_origins WHERE work_origin_id=? AND producer_key=?`, string(originID), key).Scan(&resultJSON, &originKind)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("work_origin_missing")
	}
	if err != nil {
		return out, err
	}
	if originKind != "child" {
		return out, conversationMissing("child_work_origin_kind_mismatch")
	}
	if err = json.Unmarshal([]byte(resultJSON), &out); err != nil {
		return out, admissionProtocol("receipt_corrupt", "The saved child admission receipt is invalid.")
	}
	if out.SchemaVersion != seam.ChildAdmissionSchema || out.Producer != producer.identity || out.WorkOriginID != originID {
		return seam.ChildAdmission{}, producerUnavailable("producer_scope_mismatch")
	}
	s.log.Info("conversation: child admission read", "module", "conversation", "receipt", true,
		"work_origin_id", out.WorkOriginID, "command_id", out.CommandID, "producer_revision", out.ProducerRevision)
	return out, nil
}
