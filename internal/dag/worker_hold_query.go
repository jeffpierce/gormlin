package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type holdQuery interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
	QueryRow(context.Context, string, ...any) *sql.Row
}

type holdRow struct {
	snap                                                         seam.DAGHoldSnapshot
	principal, operation, call, standing, state, proposal, child string
	spec                                                         string
	ruling, receipt, command, action, reply, proposalID          string
	created, updated, rulingCreated, received                    sql.NullString
	currentAttempt, attemptState                                 string
}

func (s *Store) readHoldRows(ctx context.Context, q holdQuery, principal string, runID seam.OpaqueID, after int64, limit int, settled bool, one seam.OpaqueID) ([]seam.DAGHoldSnapshot, bool, int64, error) {
	where := `h.principal_id=?`
	args := []any{principal}
	if runID != "" {
		where += " AND h.run_id=?"
		args = append(args, string(runID))
	}
	if !settled {
		where += ` AND h.state IN ('open','ruled','cancel_requested')`
	}
	if after > 0 {
		where += " AND h.sequence>?"
		args = append(args, after)
	}
	if one != "" {
		where += " AND h.hold_id=?"
		args = append(args, string(one))
	}
	args = append(args, limit+1)
	rows, err := q.Query(ctx, `SELECT h.hold_id,h.sequence,h.run_id,h.task_id,h.attempt_id,h.work_origin_id,h.operation_id,h.tool_call_id,h.standing_agent_id,h.question,h.evidence,h.proposal_json,h.state,h.generation,h.created_at,h.updated_at,h.child_json,t.spec_json,COALESCE(t.current_attempt_id,''),COALESCE(a.state,''),COALESCE(r.ruling_id,''),COALESCE(r.receipt_id,''),COALESCE(r.command_id,''),COALESCE(r.action,''),COALESCE(r.reply,''),COALESCE(r.proposal_id,''),COALESCE(r.created_at,''),r.received_at FROM dag_holds h JOIN dag_tasks t ON t.task_id=h.task_id LEFT JOIN dag_attempts a ON a.attempt_id=t.current_attempt_id LEFT JOIN dag_hold_rulings r ON r.hold_id=h.hold_id WHERE `+where+` ORDER BY h.sequence ASC LIMIT ?`, args...)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()
	out := make([]seam.DAGHoldSnapshot, 0, limit)
	next := after
	for rows.Next() {
		var x holdRow
		if err = rows.Scan(&x.snap.HoldID, &x.snap.Sequence, &x.snap.RunID, &x.snap.TaskID, &x.snap.AttemptID, &x.snap.WorkOriginID, &x.operation, &x.call, &x.standing, &x.snap.Question, &x.snap.Evidence, &x.proposal, &x.state, &x.snap.Generation, &x.created, &x.updated, &x.child, &x.spec, &x.currentAttempt, &x.attemptState, &x.ruling, &x.receipt, &x.command, &x.action, &x.reply, &x.proposalID, &x.rulingCreated, &x.received); err != nil {
			return nil, false, 0, err
		}
		if len(out) == limit {
			return out, true, next, nil
		}
		if err = decodeHoldRow(&x); err != nil {
			return nil, false, 0, err
		}
		var task seam.DAGTaskSpec
		if json.Unmarshal([]byte(x.spec), &task) == nil {
			x.snap.Order = task.Instructions
		}
		x.snap.WorkerAvailable = workerWaiting(s, seam.OpaqueID(x.operation), x.call)
		x.snap.CanReply = x.state == holdOpen && x.snap.AttemptID == seam.OpaqueID(x.currentAttempt) && !terminalAttempt(x.attemptState) && x.snap.WorkerAvailable
		x.snap.CanApprove = x.snap.CanReply && x.snap.Proposal != nil
		x.snap.CanCancel = (x.state == holdOpen || x.state == holdRuled) && x.snap.AttemptID == seam.OpaqueID(x.currentAttempt) && !terminalAttempt(x.attemptState)
		if !x.snap.WorkerAvailable && (x.state == holdOpen || x.state == holdRuled) {
			x.snap.UnavailableReason = "worker_not_available"
		}
		if x.snap.Proposal != nil && !x.snap.CanApprove {
			x.snap.ApprovalUnavailableReason = "worker_not_available"
		}
		out = append(out, x.snap)
		next = x.snap.Sequence
	}
	if err = rows.Err(); err != nil {
		return nil, false, 0, err
	}
	return out, false, next, nil
}

func terminalAttempt(s string) bool {
	return s == "completed" || s == "failed" || s == "cancelled" || s == "interrupted"
}
func decodeHoldRow(x *holdRow) error {
	var err error
	if x.created.Valid {
		x.snap.CreatedAt, err = time.Parse(time.RFC3339Nano, x.created.String)
		if err != nil {
			return invalid("hold_timestamp", "The saved hold timestamp is invalid.")
		}
	}
	if x.updated.Valid {
		x.snap.UpdatedAt, err = time.Parse(time.RFC3339Nano, x.updated.String)
		if err != nil {
			return invalid("hold_timestamp", "The saved hold timestamp is invalid.")
		}
	}
	if x.child != "" && json.Unmarshal([]byte(x.child), &x.snap.Child) != nil {
		return invalid("hold_child_corrupt", "The saved hold child coordinate is invalid.")
	}
	if x.proposal != "" {
		var p seam.DAGHoldProposal
		if json.Unmarshal([]byte(x.proposal), &p) != nil || p.ProposalID == "" {
			return invalid("hold_proposal_corrupt", "The saved hold proposal is invalid.")
		}
		x.snap.Proposal = &p
	}
	x.snap.State = x.state
	x.snap.OperationID = seam.OpaqueID(x.operation)
	x.snap.ToolCallID = x.call
	if x.ruling != "" {
		r := &seam.DAGHoldRuling{RulingID: seam.OpaqueID(x.ruling), ReceiptID: seam.OpaqueID(x.receipt), CommandID: seam.OpaqueID(x.command), Action: x.action, Reply: x.reply, ProposalID: seam.OpaqueID(x.proposalID)}
		if x.rulingCreated.Valid && x.rulingCreated.String != "" {
			r.CreatedAt, err = time.Parse(time.RFC3339Nano, x.rulingCreated.String)
			if err != nil {
				return invalid("hold_timestamp", "The saved ruling timestamp is invalid.")
			}
		}
		if x.received.Valid && x.received.String != "" {
			v, parseErr := time.Parse(time.RFC3339Nano, x.received.String)
			if parseErr != nil {
				return invalid("hold_timestamp", "The saved receipt timestamp is invalid.")
			}
			r.ReceivedAt = &v
		}
		x.snap.Ruling = r
	}
	return nil
}

func (s *Store) ReadWorkerHold(ctx context.Context, id seam.DAGWorkerIdentity, holdID seam.OpaqueID) (seam.DAGHoldSnapshot, error) {
	if !validHoldID(holdID) || id.OperationID == "" || id.ToolCallID == "" {
		return seam.DAGHoldSnapshot{}, invalid("hold_identity", "The worker hold identity is incomplete.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	defer tx.Close()
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	rows, _, _, err := s.readHoldRows(ctx, tx, principal, "", 0, 1, true, holdID)
	if err != nil {
		return seam.DAGHoldSnapshot{}, err
	}
	if len(rows) != 1 || rows[0].OperationID != id.OperationID || rows[0].ToolCallID != id.ToolCallID || !holdActorMatches(ctx, tx, holdID, id) {
		return seam.DAGHoldSnapshot{}, invalid("hold_actor", "The worker identity does not own this hold.")
	}
	return rows[0], nil
}

func holdActorMatches(ctx context.Context, q holdQuery, holdID seam.OpaqueID, id seam.DAGWorkerIdentity) bool {
	var op, call, standing, origin, originOp, kind, resource, principal, originStanding, originConversation, configRev, invocationOp, originJSON, acceptedJSON string
	if err := q.QueryRow(ctx, `SELECT h.operation_id,h.tool_call_id,h.standing_agent_id,h.work_origin_id,w.operation_id,w.producer_kind,w.resource_id,w.principal_id,w.standing_agent_id,w.producer_conversation_id,h.config_revision,i.operation_id,d.origin_json,d.accepted_json FROM dag_holds h JOIN work_origins w ON w.work_origin_id=h.work_origin_id JOIN work_invocations i ON i.work_origin_id=w.work_origin_id JOIN dispatch_intents d ON d.operation_id=i.operation_id WHERE h.hold_id=?`, string(holdID)).Scan(&op, &call, &standing, &origin, &originOp, &kind, &resource, &principal, &originStanding, &originConversation, &configRev, &invocationOp, &originJSON, &acceptedJSON); err != nil {
		return false
	}
	var saved struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(originJSON), &saved) != nil || saved.Origin == nil {
		return false
	}
	var accepted seam.Accepted
	if json.Unmarshal([]byte(acceptedJSON), &accepted) != nil {
		return false
	}
	w := id.Origin.Work
	return w != nil && op == string(id.OperationID) && call == id.ToolCallID && standing == string(id.StandingAgentID) && origin == string(w.WorkOriginID) && originOp == string(w.OriginOperationID) && invocationOp == string(id.OperationID) && kind == producerKind && resource == string(w.Producer.ResourceID) && principal == string(w.Producer.PrincipalID) && originStanding == string(w.Producer.StandingAgentID) && originConversation == string(w.Producer.ConversationID) && configRev == id.ConfigRevision.String() && accepted.ConfigRevision.String() == id.ConfigRevision.String() && sameWorkerOrigin(*saved.Origin, id.Origin) && saved.Endpoint == id.Origin.Endpoint
}

var _ holdQuery = (*ledger.ReadTx)(nil)
