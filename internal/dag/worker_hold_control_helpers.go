package dag

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateHoldCommand(c seam.DAGHoldRulingCommand) error {
	if !validHoldID(c.CommandID) || !validHoldID(c.TraceID) || !validHoldID(c.RunID) || !validHoldID(c.TaskID) || !validHoldID(c.ExpectedAttemptID) || !validHoldID(c.HoldID) || c.ExpectedHoldGeneration <= 0 {
		return invalid("hold_command_shape", "The hold ruling command is incomplete.")
	}
	switch c.Action {
	case "reply":
		if !validHoldText(c.Reply, 8192, true) || c.ProposalID != "" {
			return invalid("hold_reply_shape", "The reply ruling is invalid.")
		}
	case "approve_proposal":
		if !validHoldID(c.ProposalID) || c.Reply != "" {
			return invalid("hold_approval_shape", "The approval ruling is invalid.")
		}
	case "cancel":
		if c.Reply != "" || c.ProposalID != "" {
			return invalid("hold_cancel_shape", "The cancellation ruling is invalid.")
		}
	default:
		return invalid("hold_action", "The hold action is invalid.")
	}
	return nil
}

func (s *Store) saveHoldCommand(ctx context.Context, tx *ledger.WriteTx, principal string, c seam.DAGHoldRulingCommand, d string, raw []byte, m seam.DAGHoldMutation) (seam.DAGHoldMutation, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO dag_hold_commands(command_id,principal_id,request_digest,request_json,mutation_json,trace_id,run_id,task_id,attempt_id,hold_id,action,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, string(c.CommandID), principal, d, string(raw), string(b), string(c.TraceID), string(m.RunID), string(m.TaskID), string(m.AttemptID), string(c.HoldID), c.Action, now()); err != nil {
		return m, err
	}
	if err = tx.Commit(); err != nil {
		return m, err
	}
	return m, nil
}
