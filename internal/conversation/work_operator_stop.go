package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workOperatorStopAction = "operator-work-stop"

type workOperatorStopRequest struct {
	Action     string                    `json:"action"`
	WorkOrigin seam.OpaqueID             `json:"work_origin_id"`
	Producer   seam.WorkProducerIdentity `json:"producer"`
}

func workOperatorStopDigest(origin seam.OpaqueID, producer seam.WorkProducerIdentity) (string, []byte, error) {
	body, err := json.Marshal(workOperatorStopRequest{Action: workOperatorStopAction, WorkOrigin: origin, Producer: producer})
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return "", nil, admissionProtocol("work_operator_stop_bounds", "The operator stop request exceeds its bound.")
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), body, nil
}

func readWorkOperatorStopTx(ctx context.Context, q catalogReader, p *WorkProducer, origin seam.OpaqueID) (*seam.WorkOperatorStopReceipt, error) {
	return readWorkOperatorStopForIdentityTx(ctx, q, p.identity, origin, p.store.transcriptFiles)
}

func readWorkOperatorStopForIdentityTx(ctx context.Context, q catalogReader, identity seam.WorkProducerIdentity, origin seam.OpaqueID, fileStores ...*TranscriptFiles) (*seam.WorkOperatorStopReceipt, error) {
	var stopID, commandID, digest, request, receiptJSON, created string
	key, err := producerKey(identity)
	if err != nil {
		return nil, err
	}
	err = q.QueryRow(ctx, `SELECT stop_id,command_id,request_digest,request_json,receipt_json,created_at FROM work_operator_stop_intents WHERE work_origin_id=? AND producer_key=?`, origin, key).
		Scan(&stopID, &commandID, &digest, &request, &receiptJSON, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(request) > maxJournalPayload || len(receiptJSON) > maxJournalPayload {
		return nil, admissionProtocol("work_operator_stop_bounds", "The saved operator stop exceeds its read bound.")
	}
	var saved workOperatorStopRequest
	if json.Unmarshal([]byte(request), &saved) != nil || saved.Action != workOperatorStopAction || saved.WorkOrigin != origin || saved.Producer != identity {
		return nil, admissionProtocol("work_operator_stop_corrupt", "The saved operator stop request is inconsistent.")
	}
	canonicalRequest, err := json.Marshal(saved)
	actualDigest, expectedRequest, digestErr := workOperatorStopDigest(origin, identity)
	if err != nil || digestErr != nil || string(canonicalRequest) != request || string(expectedRequest) != request || actualDigest != digest ||
		!boundedIdentity(stopID, 512) || !boundedIdentity(commandID, 512) || commandID != digest {
		return nil, admissionProtocol("work_operator_stop_identity", "The saved operator stop identity is inconsistent.")
	}
	var receipt seam.WorkOperatorStopReceipt
	if json.Unmarshal([]byte(receiptJSON), &receipt) != nil || receipt.SchemaVersion != seam.WorkOperatorStopSchema || receipt.StopID != seam.OpaqueID(stopID) ||
		receipt.CommandID != seam.OpaqueID(commandID) || receipt.WorkOriginID != origin || receipt.Producer != identity {
		return nil, admissionProtocol("work_operator_stop_receipt", "The saved operator stop receipt is inconsistent.")
	}
	canonicalReceipt, err := json.Marshal(receipt)
	if err != nil || string(canonicalReceipt) != receiptJSON {
		return nil, admissionProtocol("work_operator_stop_corrupt", "The saved operator stop receipt is not canonical.")
	}
	latest, err := readLatestWorkInvocationTx(ctx, q, key, origin, fileStores...)
	if err != nil {
		return nil, err
	}
	var savedLatest string
	var savedSequence int64
	if err := q.QueryRow(ctx, "SELECT latest_operation_id,invocation_sequence FROM work_operator_stop_intents WHERE work_origin_id=? AND producer_key=?", origin, key).Scan(&savedLatest, &savedSequence); err != nil {
		return nil, err
	}
	if receipt.LatestOperationID != seam.OpaqueID(latest.OperationID) || receipt.InvocationSequence != latest.Invocation.Sequence ||
		savedLatest != latest.OperationID || savedSequence != int64(latest.Invocation.Sequence) {
		return nil, admissionProtocol("work_operator_stop_latest", "The child invocation changed after its operator stop was recorded.")
	}
	evidence, err := childOriginEvidenceForIdentityTx(ctx, q, identity, origin)
	if err != nil {
		return nil, err
	}
	if receipt.Child != evidence.Receipt.Child || receipt.Parent != evidence.Receipt.Destination {
		return nil, admissionProtocol("work_operator_stop_scope", "The operator stop is outside its original child scope.")
	}
	stamp, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || stamp.IsZero() || !receipt.CreatedAt.Equal(stamp) {
		return nil, admissionProtocol("work_operator_stop_created_at", "The operator stop time is invalid.")
	}
	return &receipt, nil
}

func requireNoWorkOperatorStop(ctx context.Context, q catalogReader, origin seam.OpaqueID) error {
	var found string
	err := q.QueryRow(ctx, "SELECT stop_id FROM work_operator_stop_intents WHERE work_origin_id=?", origin).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return workOriginStopRefusal()
}

func workOriginStopRefusal() error {
	return seam.TypedError{Code: seam.CodeCancelled, Phase: seam.PhaseCancellation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: "The child work run has an operator stop intent.", UnderlyingCause: seam.UnderlyingCause{
			Source: "internal/conversation", Type: "work_origin_operator_stop"}}
}

func (s *Store) recordWorkOperatorStop(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (seam.WorkOperatorStopReceipt, seam.WorkInvocation, bool, error) {
	var zero seam.WorkOperatorStopReceipt
	var invocation seam.WorkInvocation
	if err := p.validFor(s); err != nil {
		return zero, invocation, false, err
	}
	key, err := producerKey(p.identity)
	if err != nil {
		return zero, invocation, false, err
	}
	digest, request, err := workOperatorStopDigest(origin, p.identity)
	if err != nil {
		return zero, invocation, false, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return zero, invocation, false, err
	}
	defer tx.Rollback()
	if err = p.validFor(s); err != nil {
		return zero, invocation, false, err
	}
	if saved, readErr := readWorkOperatorStopTx(ctx, tx, p, origin); readErr != nil {
		return zero, invocation, false, readErr
	} else if saved != nil {
		latest, e := readLatestWorkInvocationTx(ctx, tx, key, origin, s.transcriptFiles)
		if e != nil {
			return zero, invocation, false, e
		}
		if err = readOriginalWorkResultTx(ctx, tx, &latest, s.transcriptFiles); err != nil {
			return zero, invocation, false, err
		}
		return *saved, latest.Invocation, true, nil
	}
	evidence, err := s.childOriginEvidenceTx(ctx, tx, p, origin)
	if err != nil {
		return zero, invocation, false, err
	}
	latest, err := readLatestWorkInvocationTx(ctx, tx, key, origin, s.transcriptFiles)
	if err != nil {
		return zero, invocation, false, err
	}
	if err = readOriginalWorkResultTx(ctx, tx, &latest, s.transcriptFiles); err != nil {
		return zero, invocation, false, err
	}
	if latest.Invocation.Result != nil {
		if latest.Invocation.Result.Outcome != seam.OutcomeCompleted {
			return zero, latest.Invocation, false, nil
		}
		var phase string
		err = tx.QueryRow(ctx, "SELECT phase FROM conversation_context_rollovers WHERE source_operation_id=?", latest.OperationID).Scan(&phase)
		if errors.Is(err, sql.ErrNoRows) {
			return zero, latest.Invocation, false, nil
		}
		if err != nil {
			return zero, invocation, false, err
		}
		if phase != "started" && phase != "handoff_ready" && phase != "committed" {
			return zero, invocation, false, admissionProtocol("work_operator_stop_rollover", "The latest rollover phase is invalid.")
		}
	}
	var revision int64
	if err = tx.QueryRow(ctx, "SELECT producer_revision FROM work_origins WHERE work_origin_id=? AND origin_kind='child'", origin).Scan(&revision); err != nil {
		return zero, invocation, false, err
	}
	if err = qualifyChildStopProducer(ctx, tx, p, revision); err != nil {
		return zero, invocation, false, err
	}
	requestID := seam.OpaqueID(digest)
	if err = checkChildResultCommandCollision(ctx, tx, requestID); err != nil {
		return zero, invocation, false, err
	}
	var originExists, operationExists int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM work_origins WHERE work_origin_id=?", origin).Scan(&originExists); err != nil {
		return zero, invocation, false, err
	}
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM dispatch_intents WHERE operation_id=?", latest.OperationID).Scan(&operationExists); err != nil {
		return zero, invocation, false, err
	}
	if originExists != 1 || operationExists != 1 {
		return zero, invocation, false, admissionProtocol("work_operator_stop_reference", "The latest invocation or child origin is not retained.")
	}
	now := time.Now().UTC()
	receipt := seam.WorkOperatorStopReceipt{SchemaVersion: seam.WorkOperatorStopSchema, StopID: seam.NewOpaqueID(), CommandID: requestID,
		WorkOriginID: origin, Producer: p.identity, Child: evidence.Receipt.Child, Parent: evidence.Receipt.Destination,
		LatestOperationID: seam.OpaqueID(latest.OperationID), InvocationSequence: latest.Invocation.Sequence, CreatedAt: now}
	receiptJSON, err := json.Marshal(receipt)
	if err != nil || len(receiptJSON) > maxJournalPayload {
		return zero, invocation, false, admissionProtocol("work_operator_stop_bounds", "The operator stop receipt exceeds its bound.")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO work_operator_stop_intents(stop_id,command_id,work_origin_id,producer_key,latest_operation_id,invocation_sequence,request_digest,request_json,receipt_json,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		receipt.StopID, receipt.CommandID, origin, key, receipt.LatestOperationID, receipt.InvocationSequence, digest, string(request), string(receiptJSON), now.Format(time.RFC3339Nano)); err != nil {
		return zero, invocation, false, err
	}
	if err = tx.Commit(); err != nil {
		return zero, invocation, false, err
	}
	return receipt, latest.Invocation, false, nil
}
