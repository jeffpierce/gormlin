package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func readChildResultTx(ctx context.Context, q catalogReader, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	var out seam.ChildResultObservation
	var body, digest, sourceDigest, kind, operation, receipt, origin, savedCreated, savedReceipt string
	var savedSequence int64
	var key string
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(producer.store); err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	err = q.QueryRow(ctx, `SELECT o.observation_json,o.request_digest,o.source_digest,o.source_kind,o.source_operation_id,o.source_receipt_id,o.child_work_origin_id,o.result_sequence,o.created_at,o.receipt_id FROM child_result_observations o WHERE o.result_id=? AND o.producer_key=?`, string(resultID), key).Scan(&body, &digest, &sourceDigest, &kind, &operation, &receipt, &origin, &savedSequence, &savedCreated, &savedReceipt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("child_result_missing")
	}
	if err != nil {
		return out, err
	}
	if len(body) > 8<<20 {
		return out, admissionProtocol("result_bounds", "The child result observation exceeds its bound.")
	}
	if err = json.Unmarshal([]byte(body), &out); err != nil {
		return out, admissionProtocol("result_corrupt", "The child result observation is invalid.")
	}
	created, terr := time.Parse(time.RFC3339Nano, savedCreated)
	if terr != nil || out.SchemaVersion != seam.ChildResultSchema || out.ResultID != resultID || out.Producer != producer.identity || out.ChildWorkOriginID != seam.OpaqueID(origin) || out.Source.Kind != kind || out.Source.OperationID != seam.OpaqueID(operation) || out.Source.ReceiptID != seam.OpaqueID(receipt) || out.SourceDigest != sourceDigest || out.ResultSequence != savedSequence || !out.CreatedAt.Equal(created) {
		return out, admissionProtocol("result_association", "The child result observation association is invalid.")
	}
	computed, err := childResultSourceDigest(out)
	if err != nil || computed != sourceDigest {
		return out, admissionProtocol("result_digest", "The child result source digest is invalid.")
	}
	if !boundedIdentity(string(resultID), 512) || !boundedIdentity(string(out.ReceiptID), 512) || out.ReceiptID == out.ResultID || string(out.ReceiptID) != savedReceipt || out.CreatedAt.IsZero() || out.ResultSequence <= 0 {
		return out, admissionProtocol("result_identity", "The child result observation identity is invalid.")
	}
	fresh, err := resolveChildOutcomeTx(ctx, q, producer, out.ChildWorkOriginID, out.Source)
	if err != nil {
		return out, err
	}
	if out.FinalAssistantReport == nil && fresh.FinalAssistantReport != nil {
		// Old observations predate the report-reference fields. Revalidate their
		// original digest without rewriting their immutable saved content.
		fresh.FinalAssistantReport, fresh.FinalAssistantContent = nil, nil
	}
	fresh.SourceDigest, err = childResultSourceDigest(fresh)
	if err != nil || fresh.SourceDigest != sourceDigest {
		return out, admissionProtocol("source_changed", "The saved child result source no longer matches its immutable observation.")
	}
	if err = producer.validFor(producer.store); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Store) ReadChildResult(ctx context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultObservation, error) {
	if producer == nil {
		return seam.ChildResultObservation{}, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultObservation{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ChildResultObservation{}, err
	}
	defer tx.Close()
	out, err := readChildResultTx(ctx, tx, producer, resultID)
	if err == nil {
		s.log.Info("conversation.child.result_read", "module", "conversation", "result_id", out.ResultID, "receipt_id", out.ReceiptID, "child_origin_id", out.ChildWorkOriginID, "source_receipt_id", out.Source.ReceiptID, "outcome", out.Outcome)
	}
	return out, err
}

func (s *Store) ReadPendingChildResults(ctx context.Context, producer *WorkProducer, afterSequence int64, limit int) (seam.PendingChildResultPage, error) {
	var out seam.PendingChildResultPage
	if producer == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err := producer.validFor(s); err != nil {
		return out, err
	}
	if afterSequence < 0 || limit < 0 || limit > 100 {
		return out, admissionProtocol("result_page_bounds", "Child result page bounds are invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT o.result_id FROM child_result_observations o WHERE o.producer_key=? AND o.result_sequence>? AND NOT EXISTS(SELECT 1 FROM child_result_deliveries d WHERE d.result_id=o.result_id) ORDER BY o.result_sequence LIMIT ?`, key, afterSequence, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	ids := make([]seam.OpaqueID, 0, limit+1)
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			return out, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	out.HasMore = len(ids) > limit
	if out.HasMore {
		ids = ids[:limit]
	}
	out.Results = make([]seam.ChildResultObservation, 0, len(ids))
	total := 0
	for _, id := range ids {
		obs, e := readChildResultTx(ctx, tx, producer, id)
		if e != nil {
			return out, e
		}
		raw, _ := json.Marshal(obs)
		total += len(raw)
		if total > 16<<20 {
			return out, admissionProtocol("result_page_bounds", "The pending child result page exceeds its bound.")
		}
		out.Results = append(out.Results, obs)
	}
	out.ThroughSequence = afterSequence
	if len(out.Results) > 0 {
		out.ThroughSequence = out.Results[len(out.Results)-1].ResultSequence
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	s.log.Info("conversation.child.results_pending", "module", "conversation", "after_sequence", afterSequence, "through_sequence", out.ThroughSequence, "count", len(out.Results), "has_more", out.HasMore)
	return out, nil
}
