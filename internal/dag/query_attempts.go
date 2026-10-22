package dag

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) readAttempts(ctx context.Context, q queryer, taskID seam.OpaqueID) ([]seam.DAGAttemptSnapshot, error) {
	rows, err := q.Query(ctx, "SELECT attempt_id,ordinal,state,work_origin_id,child_json,child_receipt_id,config_revision,COALESCE(operation_id,''),cancel_requested,cancel_response,reason,created_at FROM dag_attempts WHERE task_id=? ORDER BY ordinal", string(taskID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.DAGAttemptSnapshot{}
	for rows.Next() {
		var a seam.DAGAttemptSnapshot
		var origin, child, receipt, op, resp, reason, created string
		var cfg int64
		var cancel int
		if err = rows.Scan(&a.AttemptID, &a.Ordinal, &a.State, &origin, &child, &receipt, &cfg, &op, &cancel, &resp, &reason, &created); err != nil {
			return nil, err
		}
		if cfg <= 0 {
			return nil, invalid("attempt_config_revision", "DAG attempt configuration revision is invalid")
		}
		a.WorkOriginID = seam.OpaqueID(origin)
		a.ChildReceiptID = seam.OpaqueID(receipt)
		a.ConfigRevision = uint64(cfg)
		a.OperationID = seam.OpaqueID(op)
		a.CancelRequested = cancel != 0
		a.CancelResponse = resp
		a.Reason = reason
		a.CreatedAt, err = parseDAGTime(created)
		if err != nil {
			return nil, err
		}
		if child != "" {
			var admission seam.ChildAdmission
			if err = json.Unmarshal([]byte(child), &admission); err != nil {
				return nil, invalid("attempt_child", "DAG child admission is not valid JSON")
			}
			if admission.SchemaVersion != seam.ChildAdmissionSchema ||
				admission.WorkOriginID != a.WorkOriginID ||
				admission.ReceiptID != a.ChildReceiptID ||
				admission.ConfigRevision != a.ConfigRevision ||
				admission.Child.ConversationID == "" ||
				admission.Child.StandingAgentID == "" ||
				admission.Child.HeadID == "" {
				return nil, invalid("attempt_child", "DAG child admission linkage is invalid")
			}
			a.Child = admission.Child
		} else if a.WorkOriginID != "" || a.ChildReceiptID != "" {
			return nil, invalid("attempt_child", "DAG attempt child linkage is incomplete")
		}
		a.Results, err = s.readResults(ctx, q, a.AttemptID)
		if err != nil {
			return nil, err
		}
		a.NativeAbandonRetry, err = s.readNativeRetryForAttempt(ctx, q, taskID, a.AttemptID)
		if err != nil {
			return nil, err
		}
		a.OrdinaryOrphanRetry, err = s.readOrdinaryRetryForAttempt(ctx, q, taskID, a.AttemptID)
		if err != nil {
			return nil, err
		}
		a.Dependencies, err = s.readDeps(ctx, q, a.AttemptID)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) readResults(ctx context.Context, q queryer, attemptID seam.OpaqueID) ([]seam.DAGResultRef, error) {
	rows, err := q.Query(ctx, "SELECT result_id,receipt_id,result_sequence,source_json,outcome FROM dag_results WHERE attempt_id=? ORDER BY result_sequence", string(attemptID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.DAGResultRef{}
	for rows.Next() {
		var r seam.DAGResultRef
		var source, outcome string
		if err = rows.Scan(&r.ResultID, &r.ReceiptID, &r.Sequence, &source, &outcome); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(source), &r.Source); err != nil {
			return nil, err
		}
		r.Outcome = seam.Outcome(outcome)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) readDeps(ctx context.Context, q queryer, attemptID seam.OpaqueID) ([]seam.DAGDependencyRef, error) {
	rows, err := q.Query(ctx, "SELECT parent_task_id,parent_attempt_id,result_id,receipt_id FROM dag_dependencies WHERE attempt_id=? ORDER BY parent_task_id", string(attemptID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.DAGDependencyRef{}
	for rows.Next() {
		var d seam.DAGDependencyRef
		if err = rows.Scan(&d.TaskID, &d.AttemptID, &d.ResultID, &d.ReceiptID); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) readLogs(ctx context.Context, q queryer, runID seam.OpaqueID) ([]seam.DAGLogEntry, error) {
	rows, err := q.Query(ctx, "SELECT sequence,task_id,attempt_id,event,reason,created_at,command_id,receipt_id,outcome FROM dag_logs WHERE run_id=? ORDER BY sequence DESC LIMIT ?", string(runID), maxRecentLogs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.DAGLogEntry{}
	for rows.Next() {
		var l seam.DAGLogEntry
		var task, attempt, created string
		if err = rows.Scan(&l.Sequence, &task, &attempt, &l.Event, &l.Reason, &created, &l.CommandID, &l.ReceiptID, &l.Outcome); err != nil {
			return nil, err
		}
		l.TaskID = seam.OpaqueID(task)
		l.AttemptID = seam.OpaqueID(attempt)
		l.CreatedAt, err = parseDAGTime(created)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
