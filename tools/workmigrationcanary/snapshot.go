package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

type originRow struct {
	WorkOriginID, ProducerKey, ProducerKind, ResourceID, PrincipalID, StandingAgentID string
	ProducerConversationID, CommandID, ProducerRevision, ParentWorkOriginID           string
	SourceConversationID, SourceStandingAgentID, SourceHeadID, SourceGeneration       string
	DestinationConversationID, DestinationStandingAgentID, DestinationHeadID          string
	DestinationGeneration, ChildConversationID, ChildStandingAgentID, ChildHeadID     string
	ChildGeneration, RootConversationID, ConfigRevision, RequestDigest                string
	AcceptedCommandJSON, ResultJSON, OperationID, TraceID, ReceiptID, CreatedAt       string
}

type frameRow struct {
	FrameID, ConversationID, ConversationSequence, OperationID string
	EventKey, SchemaVersion, PayloadJSON, CreatedAt            string
}

type deliveryRow struct {
	AttachmentID, FrameID, Acknowledged, AcknowledgedAt string
}

type journalSnapshot struct {
	Origins    []originRow   `json:"origins"`
	Frames     []frameRow    `json:"frames"`
	Deliveries []deliveryRow `json:"deliveries"`
}

func snapshotHash(s journalSnapshot) string {
	raw, _ := json.Marshal(s)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func nullableString(v sql.NullString) string {
	if !v.Valid {
		return "<NULL>"
	}
	return v.String
}

func intString(v int64) string { return strconv.FormatInt(v, 10) }

func snapshotLedger(ctx context.Context, l *ledger.Ledger) (journalSnapshot, error) {
	var out journalSnapshot
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT work_origin_id,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,
		producer_conversation_id,command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,
		source_head_id,source_generation,destination_conversation_id,destination_standing_agent_id,destination_head_id,
		destination_generation,child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,
		config_revision,request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at
		FROM work_origins ORDER BY work_origin_id`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r originRow
		var producerRevision, sourceGeneration, destinationGeneration, childGeneration, configRevision int64
		var parent sql.NullString
		if err := rows.Scan(&r.WorkOriginID, &r.ProducerKey, &r.ProducerKind, &r.ResourceID, &r.PrincipalID, &r.StandingAgentID,
			&r.ProducerConversationID, &r.CommandID, &producerRevision, &parent, &r.SourceConversationID, &r.SourceStandingAgentID,
			&r.SourceHeadID, &sourceGeneration, &r.DestinationConversationID, &r.DestinationStandingAgentID, &r.DestinationHeadID,
			&destinationGeneration, &r.ChildConversationID, &r.ChildStandingAgentID, &r.ChildHeadID, &childGeneration, &r.RootConversationID,
			&configRevision, &r.RequestDigest, &r.AcceptedCommandJSON, &r.ResultJSON, &r.OperationID, &r.TraceID, &r.ReceiptID, &r.CreatedAt); err != nil {
			rows.Close()
			return out, err
		}
		r.ProducerRevision, r.ParentWorkOriginID, r.SourceGeneration = intString(producerRevision), nullableString(parent), intString(sourceGeneration)
		r.DestinationGeneration, r.ChildGeneration, r.ConfigRevision = intString(destinationGeneration), intString(childGeneration), intString(configRevision)
		out.Origins = append(out.Origins, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.Query(ctx, `SELECT frame_id,conversation_id,conversation_sequence,operation_id,event_key,schema_version,payload_json,created_at FROM conversation_frames ORDER BY frame_id`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r frameRow
		var sequence int64
		if err := rows.Scan(&r.FrameID, &r.ConversationID, &sequence, &r.OperationID, &r.EventKey, &r.SchemaVersion, &r.PayloadJSON, &r.CreatedAt); err != nil {
			rows.Close()
			return out, err
		}
		r.ConversationSequence = intString(sequence)
		out.Frames = append(out.Frames, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.Query(ctx, `SELECT attachment_id,frame_id,acknowledged,acknowledged_at FROM frame_deliveries ORDER BY attachment_id,frame_id`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r deliveryRow
		var acknowledged int64
		var acknowledgedAt sql.NullString
		if err := rows.Scan(&r.AttachmentID, &r.FrameID, &acknowledged, &acknowledgedAt); err != nil {
			rows.Close()
			return out, err
		}
		r.Acknowledged, r.AcknowledgedAt = intString(acknowledged), nullableString(acknowledgedAt)
		out.Deliveries = append(out.Deliveries, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	return out, nil
}

func foreignKeyViolations(ctx context.Context, l *ledger.Ledger) (int, error) {
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var table, parent sql.NullString
		var rowID, foreignKey sql.NullInt64
		if err := rows.Scan(&table, &rowID, &parent, &foreignKey); err != nil {
			return 0, err
		}
		count++
	}
	return count, rows.Err()
}
