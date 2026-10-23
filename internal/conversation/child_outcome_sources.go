package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadChildOutcomeSources discovers actual retained sources; capture still
// validates the entire source through the authoritative C6 reader.
func (s *Store) ReadChildOutcomeSources(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID, afterKey string, limit int) (out seam.ChildOutcomeSourcePage, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if !boundedIdentity(string(origin), 512) || len(afterKey) > 600 {
		return out, admissionProtocol("source_page_shape", "The child source cursor is invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return out, admissionProtocol("source_page_limit", "The child source page limit is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if _, err = s.childOriginEvidenceTx(ctx, tx, producer, origin); err != nil {
		return out, err
	}
	producerKey, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `WITH all_work_invocations AS (
 SELECT invocation_id,work_origin_id,command_id,operation_id FROM work_invocations
 UNION ALL SELECT invocation_id,work_origin_id,command_id,operation_id FROM work_continuation_invocations
 ) SELECT source_key,kind,operation_id,receipt_id,command_id,event_id FROM (
 SELECT 'admission_decision:'||d.receipt_id source_key,'admission_decision' kind,
 json_extract(d.observation_json,'$.operation_id') operation_id,d.receipt_id,d.command_id,'' event_id
 FROM work_dispatch_decisions d WHERE d.work_origin_id=?
 UNION ALL
 SELECT 'provider_result:'||json_extract(f.payload_json,'$.receipt_id'),'provider_result',i.operation_id,
 json_extract(f.payload_json,'$.receipt_id'),'',''
 FROM all_work_invocations i JOIN conversation_frames f ON f.operation_id=i.operation_id AND f.event_key='result'
 WHERE i.work_origin_id=? AND f.schema_version=?
 UNION ALL
 SELECT DISTINCT 'conversation_result:'||json_extract(f.payload_json,'$.receipt_id'),'conversation_result',d.operation_id,
 json_extract(f.payload_json,'$.receipt_id'),'',''
 FROM all_work_invocations i JOIN work_origins w ON w.work_origin_id=i.work_origin_id
 JOIN dispatch_intents original ON original.operation_id=i.operation_id
 JOIN dispatch_intents d ON d.conversation_id=original.conversation_id AND d.operation_id<>i.operation_id
 JOIN conversation_frames first ON first.operation_id=i.operation_id AND first.event_key='accepted'
 JOIN conversation_frames later ON later.operation_id=d.operation_id AND later.event_key='accepted'
 JOIN conversation_frames f ON f.operation_id=d.operation_id AND f.event_key='result'
 WHERE i.work_origin_id=? AND f.schema_version=? AND first.schema_version=? AND later.schema_version=?
 AND NOT EXISTS (SELECT 1 FROM all_work_invocations registered WHERE registered.operation_id=d.operation_id)
 AND later.conversation_sequence>first.conversation_sequence AND d.expected_generation>=original.expected_generation
 AND json_extract(d.accepted_json,'$.standing_agent_id')=json_extract(original.accepted_json,'$.standing_agent_id')
 AND COALESCE(json_extract(d.origin_json,'$.origin.work.producer.principal_id'),json_extract(d.origin_json,'$.endpoint.principal_id'))=w.principal_id
 UNION ALL
 SELECT 'recovered_completion:'||json_extract(e.observation_json,'$.receipt_id'),'recovered_completion',i.operation_id,
 json_extract(e.observation_json,'$.receipt_id'),'',e.event_id
 FROM all_work_invocations i JOIN provider_recovery_events e ON e.operation_id=i.operation_id AND e.event_kind='adopt_completed'
 WHERE i.work_origin_id=?
 UNION ALL
 SELECT 'recovery_retirement:'||json_extract(e.observation_json,'$.recovery_retirement.receipt_id'),'recovery_retirement',i.operation_id,
 json_extract(e.observation_json,'$.recovery_retirement.receipt_id'),'',e.event_id
 FROM all_work_invocations i JOIN provider_recovery_events e ON e.operation_id=i.operation_id AND e.event_kind='continue_saved'
 WHERE i.work_origin_id=? AND json_extract(e.observation_json,'$.recovery_retirement.receipt_id') IS NOT NULL AND json_extract(e.observation_json,'$.recovery_retirement.receipt_id') <> ''
 UNION ALL
 SELECT 'ordinary_local_abandon:'||a.receipt_id,'ordinary_local_abandon',i.operation_id,a.receipt_id,'',''
 FROM all_work_invocations i JOIN orphan_releases r ON r.source_operation_id=i.operation_id
 JOIN conversation_actions a ON a.command_id=r.command_id AND a.action='orphan-release'
 WHERE i.work_origin_id=?
 UNION ALL
 SELECT 'native_local_abandon:'||a.receipt_id,'native_local_abandon',i.operation_id,a.receipt_id,'',''
 FROM all_work_invocations i JOIN orphan_releases r ON r.source_operation_id=i.operation_id
 JOIN conversation_actions a ON a.command_id=r.command_id AND a.action='native-orphan-abandon'
 WHERE i.work_origin_id=?
 UNION ALL
 SELECT 'unadmitted_stop:'||s.receipt_id,'unadmitted_stop',s.operation_id,s.receipt_id,'',''
 FROM child_stop_intents s WHERE s.child_work_origin_id=?
 UNION ALL
 SELECT 'operator_work_stop:'||s.stop_id,'operator_work_stop',s.latest_operation_id,s.stop_id,'',''
 FROM work_operator_stop_intents s JOIN conversation_context_rollovers cr ON cr.source_operation_id=s.latest_operation_id
 JOIN conversation_frames f ON f.operation_id=s.latest_operation_id AND f.event_key='result' AND f.schema_version=?
 WHERE s.work_origin_id=? AND json_extract(f.payload_json,'$.outcome')='completed'
 ) sources WHERE sources.source_key>? AND (sources.kind='operator_work_stop' OR NOT EXISTS (
 SELECT 1 FROM conversation_context_rollovers cr WHERE cr.source_operation_id=sources.operation_id)
 OR (sources.kind='provider_result' AND EXISTS (SELECT 1 FROM conversation_frames f WHERE f.operation_id=sources.operation_id AND f.event_key='result' AND json_extract(f.payload_json,'$.outcome')<>'completed'))
 ) ORDER BY source_key LIMIT ?`, origin, origin, seam.SchemaResult, origin, seam.SchemaResult, seam.SchemaAccepted, seam.SchemaAccepted, origin, origin, origin, origin, origin, seam.SchemaResult, origin, afterKey, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	candidates := make([]seam.ChildOutcomeSource, 0, limit+1)
	for rows.Next() {
		var item seam.ChildOutcomeSource
		if err = rows.Scan(&item.Key, &item.Source.Kind, &item.Source.OperationID, &item.Source.ReceiptID, &item.Source.DecisionCommandID, &item.Source.RecoveryEventID); err != nil {
			return out, err
		}
		if err = validateChildResultSource(item.Source); err != nil {
			return out, err
		}
		if item.Key != item.Source.Kind+":"+string(item.Source.ReceiptID) {
			return out, admissionProtocol("source_page_identity", "The source cursor identity is inconsistent.")
		}
		candidates = append(candidates, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	out.ThroughKey = afterKey
	out.Sources = make([]seam.ChildOutcomeSource, 0, limit)
	if len(candidates) > limit {
		out.HasMore = true
		candidates = candidates[:limit]
	}
	for _, item := range candidates {
		out.ThroughKey = item.Key
		_, refusalErr := readCaptureRefusalBySourceTx(ctx, tx, producerKey, origin, item.Source)
		if refusalErr == nil {
			continue
		}
		if !errors.Is(refusalErr, sql.ErrNoRows) {
			return seam.ChildOutcomeSourcePage{}, refusalErr
		}
		out.Sources = append(out.Sources, item)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(raw) > 16<<20 {
		return seam.ChildOutcomeSourcePage{}, admissionProtocol("source_page_bounds", "The child source page exceeds its read bound.")
	}
	return out, nil
}

// ReadConversationCoordinate reads an exact historical conversation identity,
// never the current Main route or selected UI attachment.
func (s *Store) ReadConversationCoordinate(ctx context.Context, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	if !boundedIdentity(string(id), 512) {
		return seam.ConversationCoordinate{}, admissionProtocol("coordinate_identity", "The conversation identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationCoordinate{}, err
	}
	defer tx.Close()
	return coordinateTx(ctx, tx, id)
}
