package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadChildResultCaptureRefusals(ctx context.Context, request seam.ChildResultCaptureRefusalRequest) (seam.ChildResultCaptureRefusalPage, error) {
	var out seam.ChildResultCaptureRefusalPage
	if s == nil || s.ledger == nil || request.Endpoint.EndpointID == "" || request.Endpoint.Generation <= 0 || request.Endpoint.PrincipalID == "" || request.Endpoint.HostID == "" ||
		!boundedIdentity(string(request.ParentConversationID), 512) || request.AfterSequence < 0 || request.Limit < 0 || request.Limit > 100 {
		return out, admissionProtocol("capture_refusal_read_request", "The child capture refusal request is incomplete or outside its bounds.")
	}
	limit := request.Limit
	if limit == 0 {
		limit = 25
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, request.Endpoint); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT r.child_work_origin_id,r.producer_key,r.source_kind,r.source_receipt_id,r.sequence
		FROM child_result_capture_refusals r JOIN work_origins w ON w.work_origin_id=r.child_work_origin_id
		WHERE r.parent_conversation_id=? AND w.principal_id=? AND r.sequence>? ORDER BY r.sequence LIMIT ?`,
		string(request.ParentConversationID), string(request.Endpoint.PrincipalID), request.AfterSequence, limit+1)
	if err != nil {
		return out, err
	}
	type rowIdentity struct {
		origin, producer, kind, receipt string
		sequence                        int64
	}
	ids := make([]rowIdentity, 0, limit+1)
	for rows.Next() {
		var id rowIdentity
		if err = rows.Scan(&id.origin, &id.producer, &id.kind, &id.receipt, &id.sequence); err != nil {
			rows.Close()
			return out, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	out.SchemaVersion = seam.ChildResultCaptureRefusalSchema
	out.Refusals = make([]seam.ChildResultCaptureRefusal, 0, min(len(ids), limit))
	if len(ids) > limit {
		out.HasMore = true
		ids = ids[:limit]
	}
	out.ThroughSequence = request.AfterSequence
	for _, id := range ids {
		refusal, readErr := readCaptureRefusalBySourceTx(ctx, tx, id.producer, seam.OpaqueID(id.origin), seam.ChildResultSource{Kind: id.kind, ReceiptID: seam.OpaqueID(id.receipt)})
		if readErr != nil {
			return seam.ChildResultCaptureRefusalPage{}, readErr
		}
		if refusal.ParentConversationID != request.ParentConversationID || refusal.Sequence != id.sequence {
			return seam.ChildResultCaptureRefusalPage{}, admissionProtocol("capture_refusal_read_association", "The saved child capture refusal does not belong to this parent conversation.")
		}
		out.Refusals = append(out.Refusals, refusal)
		out.ThroughSequence = refusal.Sequence
	}
	if raw, marshalErr := json.Marshal(out); marshalErr != nil || len(raw) > 16<<20 {
		return seam.ChildResultCaptureRefusalPage{}, admissionProtocol("capture_refusal_read_bounds", "The child capture refusal page exceeds its read bound.")
	}
	return out, nil
}
