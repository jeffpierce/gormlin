package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

func verifySourceTriggers(ctx context.Context, l *ledger.Ledger) (bool, bool, error) {
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		"trigger-dispatch", "trigger-command", "conv-root", "head-trigger", 0, `{}`, `{}`, `{}`, "accepted", 1, fixtureTime); err != nil {
		return false, false, fmt.Errorf("source dispatch trigger insert: %w", err)
	}
	var dispatchOwner, workOwner, conversationID sql.NullString
	if err := tx.QueryRow(ctx, `SELECT dispatch_operation_id,work_origin_id,conversation_id FROM conversation_frame_operations WHERE operation_id=?`, "trigger-dispatch").Scan(&dispatchOwner, &workOwner, &conversationID); err != nil {
		return false, false, fmt.Errorf("read dispatch trigger owner: %w", err)
	}
	if dispatchOwner.String != "trigger-dispatch" || workOwner.Valid || conversationID.String != "conv-root" {
		return false, false, errors.New("dispatch source trigger registered the wrong owner")
	}
	if err := insertWakeTriggerOrigin(ctx, tx, "trigger-wake", "trigger-work-operation"); err != nil {
		return false, false, err
	}
	if err := tx.QueryRow(ctx, `SELECT dispatch_operation_id,work_origin_id,conversation_id FROM conversation_frame_operations WHERE operation_id=?`, "trigger-work-operation").Scan(&dispatchOwner, &workOwner, &conversationID); err != nil {
		return false, false, fmt.Errorf("read work trigger owner: %w", err)
	}
	if dispatchOwner.Valid || workOwner.String != "trigger-wake" || conversationID.String != "conv-root" {
		return false, false, errors.New("work source trigger registered the wrong owner")
	}
	if err := insertWakeTriggerOrigin(ctx, tx, "trigger-collision", "trigger-dispatch"); err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed: conversation_frame_operations.operation_id") {
		return false, false, fmt.Errorf("source trigger collision did not preserve exact owner-conflict cause: %v", err)
	}
	var collisionRows int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM work_origins WHERE work_origin_id='trigger-collision'").Scan(&collisionRows); err != nil || collisionRows != 0 {
		return false, false, fmt.Errorf("source trigger collision leaked origin: count=%d error=%v", collisionRows, err)
	}
	if err := tx.Rollback(); err != nil {
		return false, false, err
	}
	return true, true, nil
}

func insertWakeTriggerOrigin(ctx context.Context, tx *ledger.WriteTx, id, operation string) error {
	_, err := tx.Exec(ctx, `INSERT INTO work_origins(
		work_origin_id,origin_kind,producer_key,producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id,
		command_id,producer_revision,parent_work_origin_id,source_conversation_id,source_standing_agent_id,source_head_id,source_generation,
		destination_conversation_id,destination_standing_agent_id,destination_head_id,destination_generation,
		child_conversation_id,child_standing_agent_id,child_head_id,child_generation,root_conversation_id,config_revision,
		request_digest,accepted_command_json,result_json,operation_id,trace_id,receipt_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, "wake", "trigger-producer-"+id, "conversation.wake.receipt", "resource-"+id, "principal-witness", "agent:prime:main", "conv-root",
		"command-"+id, 1, nil, "conv-root", "agent:prime:main", "head-witness", 0,
		"conv-root", "agent:prime:main", "head-witness", 0, nil, nil, nil, nil, "conv-root", 1,
		"digest-"+id, `{}`, `{}`, operation, "trace-"+id, "receipt-"+id, fixtureTime)
	if err != nil {
		return fmt.Errorf("insert source trigger origin %s: %w", id, err)
	}
	return nil
}
