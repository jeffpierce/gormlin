package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) QueryDAG(ctx context.Context, q seam.DAGQuery) (out seam.DAGSnapshot, err error) {
	if q.Limit < 0 || q.Limit > maxPage || q.BeforeSequence < 0 || q.HoldsAfterSequence < 0 || q.HoldLimit < 0 || q.HoldLimit > maxPage {
		return out, invalid("query_bounds", "DAG query bounds are invalid")
	}
	if q.Limit == 0 {
		q.Limit = 25
	}
	if q.HoldLimit == 0 {
		q.HoldLimit = 25
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	closed := false
	defer func() {
		if !closed {
			_ = tx.Close()
		}
	}()
	if err = s.conversations.ValidateEndpointReadTx(ctx, tx, q.Endpoint); err != nil {
		return out, err
	}
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM surface_endpoints WHERE endpoint_id=?", string(q.Endpoint.EndpointID)).Scan(&principal); err != nil {
		return out, err
	}
	if principal != string(q.Endpoint.PrincipalID) {
		return out, invalid("principal_scope", "DAG query principal does not match endpoint")
	}
	out.SchemaVersion = seam.DAGSnapshotSchema
	out.GeneratedAt = time.Now().UTC()
	out.Holds = []seam.DAGHoldSnapshot{}
	out.Revision, err = s.revision(ctx, tx)
	if err != nil {
		return out, err
	}
	args := []any{principal}
	where := "r.principal_id=?"
	if q.BeforeSequence > 0 {
		where += " AND r.sequence<?"
		args = append(args, q.BeforeSequence)
	}
	rows, err := tx.Query(ctx, "SELECT r.run_id,r.sequence,r.title,r.state,r.revision,r.parent_conversation_id,r.parent_standing_agent_id,r.parent_head_id,r.parent_generation,r.created_at FROM dag_runs r WHERE "+where+" ORDER BY r.sequence DESC LIMIT ?", append(args, q.Limit+1)...)
	if err != nil {
		return out, err
	}
	summaries, err := scanSummaries(rows)
	if err != nil {
		return out, err
	}
	out.HasMore = len(summaries) > q.Limit
	if out.HasMore {
		summaries = summaries[:q.Limit]
	}
	out.Runs = summaries
	if len(summaries) > 0 && out.HasMore {
		out.NextBeforeSequence = summaries[len(summaries)-1].Sequence
	}
	if q.RunID != "" {
		var owner string
		if err = tx.QueryRow(ctx, "SELECT principal_id FROM dag_runs WHERE run_id=?", string(q.RunID)).Scan(&owner); err != nil {
			return out, err
		}
		if owner != principal {
			return out, invalid("principal_scope", "DAG run belongs to another principal")
		}
		r, er := s.readRun(ctx, tx, q.RunID, principal)
		if er != nil {
			return out, er
		}
		out.Run = &r
	}
	holds, moreHolds, nextHold, err := s.readHoldRows(ctx, tx, principal, q.RunID, q.HoldsAfterSequence, q.HoldLimit, q.IncludeSettledHolds, "")
	if err != nil {
		return out, err
	}
	out.Holds = holds
	out.HoldsHasMore = moreHolds
	if moreHolds {
		out.NextHoldSequence = nextHold
	}
	if err = s.projectSnapshot(ctx, tx, principal, &out); err != nil {
		return seam.DAGSnapshot{}, err
	}
	err = tx.Close()
	closed = true
	if err != nil {
		return seam.DAGSnapshot{}, err
	}
	out.Agents, err = s.configuration.HydrateDAGAgents(ctx, out.ConfigurationRevision, out.Agents)
	if err != nil {
		return seam.DAGSnapshot{}, err
	}
	if b, _ := json.Marshal(out); len(b) > 16<<20 {
		return seam.DAGSnapshot{}, invalid("snapshot_bound", "DAG snapshot exceeds its bound")
	}
	return out, nil
}

func scanSummaries(rows *sql.Rows) ([]seam.DAGRunSummary, error) {
	defer rows.Close()
	out := []seam.DAGRunSummary{}
	for rows.Next() {
		var r seam.DAGRunSummary
		var conv, agent, head, created string
		if err := rows.Scan(&r.RunID, &r.Sequence, &r.Title, &r.State, &r.Revision, &conv, &agent, &head, &r.Parent.Generation, &created); err != nil {
			return nil, err
		}
		r.Parent.ConversationID = seam.OpaqueID(conv)
		r.Parent.StandingAgentID = seam.OpaqueID(agent)
		r.Parent.HeadID = seam.OpaqueID(head)
		createdAt, parseErr := parseDAGTime(created)
		if parseErr != nil {
			return nil, parseErr
		}
		r.CreatedAt = createdAt
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) readRun(ctx context.Context, q queryer, runID seam.OpaqueID, principal string) (out seam.DAGRunSnapshot, err error) {
	var bind, def string
	var created string
	if err = q.QueryRow(ctx, `SELECT run_id,sequence,title,state,revision,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,created_at,definition_digest,parent_binding_json,definition_json FROM dag_runs WHERE run_id=?`, string(runID)).Scan(&out.RunID, &out.Sequence, &out.Title, &out.State, &out.Revision, &out.Parent.ConversationID, &out.Parent.StandingAgentID, &out.Parent.HeadID, &out.Parent.Generation, &created, &out.DefinitionDigest, &bind, &def); err != nil {
		return out, err
	}
	out.CreatedAt, err = parseDAGTime(created)
	if err != nil {
		return out, err
	}
	if rawDigest([]byte(def)) != out.DefinitionDigest {
		return out, invalid("definition_digest", "DAG run definition digest is invalid")
	}
	selection, decodeErr := decodeDAGSelection(bind)
	if decodeErr != nil {
		err = decodeErr
		return out, err
	}
	out.ParentBinding, out.ParentRouteModel = selection.Binding, selection.RouteModel
	var definition seam.DAGDefinition
	if err = json.Unmarshal([]byte(def), &definition); err != nil {
		return out, err
	}
	rows, err := q.Query(ctx, "SELECT task_id,task_key,spec_json,state,reason,current_attempt_id FROM dag_tasks WHERE run_id=? ORDER BY rowid", string(runID))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t seam.DAGTaskSnapshot
		var key, spec, state, reason string
		var current sql.NullString
		if err = rows.Scan(&t.TaskID, &key, &spec, &state, &reason, &current); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(spec), &t.Spec); err != nil {
			return out, err
		}
		if t.Spec.Key == "" {
			t.Spec.Key = key
		}
		t.State = tState(state)
		t.Reason = reason
		if current.Valid {
			t.CurrentAttemptID = seam.OpaqueID(current.String)
		}
		t.Attempts, err = s.readAttempts(ctx, q, t.TaskID)
		if err != nil {
			return out, err
		}
		t.EffectiveResultID, err = s.readEffectiveResultID(ctx, q, t)
		if err != nil {
			return out, err
		}
		out.Tasks = append(out.Tasks, t)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.Logs, err = s.readLogs(ctx, q, runID)
	if err != nil {
		return out, err
	}
	var first sql.NullInt64
	if err = q.QueryRow(ctx, "SELECT MIN(sequence) FROM dag_logs WHERE run_id=?", string(runID)).Scan(&first); err == nil && first.Valid && first.Int64 > 1 {
		out.LogsPrunedThrough = first.Int64 - 1
	}
	if err != nil {
		return out, err
	}
	out.Workspace, err = s.readRunWorkspace(ctx, q, runID)
	if err != nil {
		return out, err
	}
	out.LogExport, err = s.latestLogExport(ctx, q, principal, runID)
	return out, err
}

func (s *Store) latestLogExport(ctx context.Context, q queryer, principal string, runID seam.OpaqueID) (*seam.DAGLogExportReceipt, error) {
	var out seam.DAGLogExportReceipt
	var command, receipt, created string
	err := q.QueryRow(ctx, `SELECT command_id,receipt_id,run_revision,created_at,first_sequence,last_sequence,entry_count,pruned_through,digest,size,media_type,uri,path FROM dag_log_exports WHERE principal_id=? AND run_id=? ORDER BY rowid DESC LIMIT 1`, principal, string(runID)).Scan(&command, &receipt, &out.RunRevision, &created, &out.FirstSequence, &out.LastSequence, &out.EntryCount, &out.PrunedThrough, &out.Digest, &out.Size, &out.MediaType, &out.URI, &out.Path)
	if sqlNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.SchemaVersion, out.CommandID, out.ReceiptID, out.PrincipalID, out.RunID = seam.DAGLogExportedSchema, seam.OpaqueID(command), seam.OpaqueID(receipt), seam.OpaqueID(principal), runID
	out.CreatedAt, err = parseDAGTime(created)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
func parseDAGTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, invalid("timestamp_missing", "DAG state timestamp is missing")
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, invalid("timestamp_invalid", "DAG state timestamp is invalid")
	}
	return t, nil
}

func tState(s string) string { return s }

type queryer interface {
	conversation.StoreBoundWorkInvocationReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) ScanRuns(ctx context.Context, afterSequence int64, limit int) ([]seam.DAGRunSummary, bool, error) {
	if afterSequence < 0 || limit < 0 || limit > maxPage {
		return nil, false, invalid("scan_bounds", "DAG run scan bounds are invalid")
	}
	if limit == 0 {
		limit = 25
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, "SELECT run_id,sequence,title,state,revision,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,created_at FROM dag_runs WHERE sequence>? ORDER BY sequence ASC LIMIT ?", afterSequence, limit+1)
	if err != nil {
		return nil, false, err
	}
	out, err := scanSummaries(rows)
	if err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}
