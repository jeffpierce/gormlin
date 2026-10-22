package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

const fixtureTime = "2026-09-18T01:00:00.000000000Z"

func seedFixture(ctx context.Context, l *ledger.Ledger) error {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range []string{"conv-root", "conv-child-1", "conv-child-2", "conv-child-3"} {
		if _, err := tx.Exec(ctx, `INSERT INTO conversations(conversation_id,standing_agent_id,created_at) VALUES(?,?,?)`, id, "agent:prime:main", fixtureTime); err != nil {
			return fmt.Errorf("seed conversation %s: %w", id, err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_principals(singleton,principal_id,created_at) VALUES(1,?,?)`, "principal-witness", fixtureTime); err != nil {
		return fmt.Errorf("seed principal: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO surface_endpoints(endpoint_id,endpoint_generation,principal_id,host_id,closed,created_at) VALUES(?,?,?,?,0,?)`,
		"endpoint-witness", 1, "principal-witness", "host-witness", fixtureTime); err != nil {
		return fmt.Errorf("seed endpoint: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_attachments(attachment_id,attachment_revision,endpoint_id,endpoint_generation,conversation_id,acknowledged_sequence,closed,created_at) VALUES(?,?,?,?,?,?,0,?)`,
		"attachment-witness", 1, "endpoint-witness", 1, "conv-root", 1, fixtureTime); err != nil {
		return fmt.Errorf("seed attachment: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		"provider-operation-witness", "provider-command-witness", "conv-root", "head-witness", 0, `{"fixture":"provider-command"}`, `{"fixture":"provider-accepted"}`, `{"fixture":"provider-origin"}`, "completed", 0, fixtureTime); err != nil {
		return fmt.Errorf("seed provider dispatch owner: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO conversation_frames(frame_id,conversation_id,conversation_sequence,operation_id,event_key,schema_version,payload_json,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		"provider-frame-witness", "conv-root", 1, "provider-operation-witness", "result", "gormlin.message.result.v1", `{"fixture":"provider-frame"}`, fixtureTime); err != nil {
		return fmt.Errorf("seed provider frame: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO frame_deliveries(attachment_id,frame_id,acknowledged,acknowledged_at) VALUES(?,?,1,?)`,
		"attachment-witness", "provider-frame-witness", "2026-09-18T01:01:00.000000000Z"); err != nil {
		return fmt.Errorf("seed acknowledged delivery: %w", err)
	}
	for i, origin := range []struct {
		id, parent, child, operation string
	}{
		{"origin-a", "", "conv-child-1", "work-operation-a"},
		{"origin-b", "origin-a", "conv-child-2", "work-operation-b"},
		{"origin-c", "origin-b", "conv-child-3", "work-operation-c"},
	} {
		if err := insertPre21Origin(ctx, tx, origin.id, origin.parent, origin.child, origin.operation, i); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fixture: %w", err)
	}
	return nil
}

func insertPre21Origin(ctx context.Context, tx *ledger.WriteTx, id, parent, child, operation string, ordinal int) error {
	var parentValue any
	if parent != "" {
		parentValue = parent
	}
	accepted := fmt.Sprintf(`{"fixture":"accepted-%s"}`, id)
	result := fmt.Sprintf(`{"fixture":"result-%s"}`, id)
	_, err := tx.Exec(ctx, `INSERT INTO work_origins(
		work_origin_id,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
		command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
		child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
		request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, "producer-key-"+id, "conversation.new.receipt", "resource-"+id, "principal-witness", "agent:prime:main", "conv-root",
		"command-"+id, int64(7+ordinal), parentValue, "conv-root", "agent:prime:main", "head-witness", int64(ordinal),
		"conv-root", "agent:prime:main", "head-witness", int64(ordinal), child, "agent:prime:main", "head-"+child, int64(ordinal+1),
		"conv-root", int64(11+ordinal), "digest-"+id, accepted, result, operation, "trace-"+id, "receipt-"+id, fixtureTime)
	if err != nil {
		return fmt.Errorf("seed nested origin %s: %w", id, err)
	}
	return nil
}
