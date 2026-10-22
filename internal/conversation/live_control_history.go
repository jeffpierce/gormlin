package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) History(ctx context.Context, actor seam.LiveControlActor, query seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	if !boundedIdentity(string(actor.PrincipalID), 512) {
		return nil, admissionProtocol("live_control_principal", "The live-control history principal is invalid.")
	}
	if !boundedIdentity(string(query.OperationID), 512) || (query.UsageAttemptID != "" && !boundedIdentity(string(query.UsageAttemptID), 512)) {
		return nil, admissionProtocol("live_control_history_target", "The control history operation is invalid.")
	}
	limit := query.Limit
	if limit <= 0 || limit > seam.LiveControlMaxHistory {
		limit = seam.LiveControlMaxHistory
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err := validateLiveControlActorReadTx(ctx, tx, actor); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT receipt_id,control_operation_id,control_trace_id,command_id,action,text,request_digest,target_json,waiter_json,state,result_json,created_at,updated_at FROM live_control_commands
		WHERE principal_id=? AND operation_id=? AND (?='' OR usage_attempt_id=?)
		ORDER BY updated_at DESC LIMIT ?`, string(actor.PrincipalID), string(query.OperationID), string(query.UsageAttemptID), string(query.UsageAttemptID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]seam.LiveControlReceipt, 0, limit)
	for rows.Next() {
		var receiptID, operationID, traceID, commandID, action, text, digest, savedTarget, state, createdAt, updatedAt string
		var waiterRaw sql.NullString
		var resultRaw sql.NullString
		if err := rows.Scan(&receiptID, &operationID, &traceID, &commandID, &action, &text, &digest, &savedTarget, &waiterRaw, &state, &resultRaw, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		var saved seam.LiveControlTarget
		var result seam.LiveControlResult
		if json.Unmarshal([]byte(savedTarget), &saved) != nil {
			return nil, fmt.Errorf("live control history contains malformed receipt %q", receiptID)
		}
		waiter, err := decodeWaiter(waiterRaw)
		if err != nil {
			return nil, fmt.Errorf("live control history contains malformed waiter %q", receiptID)
		}
		if saved.OperationID != query.OperationID || (query.UsageAttemptID != "" && saved.UsageAttemptID != query.UsageAttemptID) {
			continue
		}
		if resultRaw.Valid {
			if json.Unmarshal([]byte(resultRaw.String), &result) != nil {
				return nil, fmt.Errorf("live control history contains malformed result %q", receiptID)
			}
		} else {
			result = seam.LiveControlResult{State: state, Target: saved}
		}
		created, err := parseLiveControlTime(createdAt)
		if err != nil {
			return nil, err
		}
		updated, err := parseLiveControlTime(updatedAt)
		if err != nil {
			return nil, err
		}
		out = append(out, seam.LiveControlReceipt{OperationID: seam.OpaqueID(operationID), TraceID: seam.OpaqueID(traceID), ReceiptID: seam.OpaqueID(receiptID), CommandID: seam.OpaqueID(commandID), Action: seam.LiveControlAction(action), State: result.State, Digest: digest, Text: text, Waiter: waiter, Target: saved, Result: result, CreatedAt: created, UpdatedAt: updated, FinishedAt: result.FinishedAt})
		if len(out) == limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func parseLiveControlTime(raw string) (t time.Time, err error) {
	return time.Parse(time.RFC3339Nano, raw)
}
