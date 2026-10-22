package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type holdCommandDigest struct {
	Endpoint seam.SurfaceEndpoint      `json:"endpoint"`
	Command  seam.DAGHoldRulingCommand `json:"command"`
}

func holdTyped(err error) *seam.TypedError {
	var t seam.TypedError
	if errors.As(err, &t) {
		return &t
	}
	return &seam.TypedError{Code: seam.CodeDAGInvalid, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: "The hold command was refused.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "hold_refused"}}
}
func holdReply(s seam.DAGHoldSnapshot) seam.DAGHoldWaitReply {
	return seam.DAGHoldWaitReply{SchemaVersion: seam.DAGHoldWaitReplySchema, HoldID: s.HoldID, HoldGeneration: s.Generation, RunID: s.RunID, TaskID: s.TaskID, AttemptID: s.AttemptID, Ruling: *s.Ruling, Proposal: s.Proposal}
}

func (s *Store) ReceiveHoldRuling(ctx context.Context, id seam.DAGWorkerIdentity, holdID seam.OpaqueID, generation int64) (seam.DAGHoldWaitReply, bool, error) {
	if !validHoldID(holdID) || id.OperationID == "" || id.ToolCallID == "" || generation <= 0 {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_receive_shape", "The hold receive identity is invalid.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	defer tx.Rollback()
	var principal string
	if err = tx.QueryRow(ctx, "SELECT principal_id FROM conversation_principals WHERE singleton=1").Scan(&principal); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	rows, _, _, err := s.readHoldRows(ctx, tx, principal, "", 0, 1, true, holdID)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if len(rows) != 1 {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_missing", "The worker hold is unavailable.")
	}
	snap := rows[0]
	if snap.OperationID != id.OperationID || snap.ToolCallID != id.ToolCallID || !holdActorMatches(ctx, tx, holdID, id) {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_actor", "The worker identity does not own this hold.")
	}
	if snap.State == holdReleased && snap.Ruling != nil {
		return holdReply(snap), true, nil
	}
	if snap.State != holdRuled {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	if generation != snap.Generation {
		return seam.DAGHoldWaitReply{}, false, conflict("hold_generation_stale", "The hold generation changed; read it again.")
	}
	if !workerWaiting(s, id.OperationID, id.ToolCallID) {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	var current, state string
	if err = tx.QueryRow(ctx, "SELECT t.current_attempt_id,a.state FROM dag_tasks t JOIN dag_attempts a ON a.attempt_id=t.current_attempt_id WHERE t.task_id=?", string(snap.TaskID)).Scan(&current, &state); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if current != string(snap.AttemptID) || terminalAttempt(state) {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	received := now()
	if _, err = tx.Exec(ctx, "UPDATE dag_hold_rulings SET received_at=? WHERE hold_id=? AND received_at IS NULL", received, string(holdID)); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_holds SET state=?,generation=generation+1,updated_at=? WHERE hold_id=? AND state=? AND generation=?", holdReleased, received, string(holdID), holdRuled, generation); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if _, err = s.bump(ctx, tx); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(snap.RunID)); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if err = s.appendLog(ctx, tx, snap.RunID, "worker_hold_released", string(snap.TaskID), string(snap.AttemptID), "ruling_consumed"); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	snap.State = holdReleased
	snap.Generation++
	v := receivedTime(received)
	if snap.Ruling != nil {
		snap.Ruling.ReceivedAt = &v
	}
	return holdReply(snap), true, nil
}

func receivedTime(v string) (t time.Time) { t, _ = time.Parse(time.RFC3339Nano, v); return }

func (s *Store) RuleHold(ctx context.Context, cmd seam.DAGHoldRulingCommand) (seam.DAGHoldMutation, error) {
	if err := validateHoldCommand(cmd); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	request := holdCommandDigest{Endpoint: cmd.Endpoint, Command: cmd}
	legacyDigest, raw, err := digest(request)
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	stable := cmd
	stable.ExpectedRevision = 0
	stable.ExpectedConfigRevision = 0
	rawDigestValue, _, err := digest(holdCommandDigest{Endpoint: cmd.Endpoint, Command: stable})
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	defer tx.Rollback()
	principal := string(cmd.Endpoint.PrincipalID)
	var savedPrincipal, savedDigest, savedJSON string
	err = tx.QueryRow(ctx, "SELECT principal_id,request_digest,mutation_json FROM dag_hold_commands WHERE command_id=?", string(cmd.CommandID)).Scan(&savedPrincipal, &savedDigest, &savedJSON)
	if err == nil {
		if savedPrincipal != principal || (savedDigest != rawDigestValue && savedDigest != legacyDigest) {
			return seam.DAGHoldMutation{}, conflict("hold_command_changed", "This hold command already has a different request.")
		}
		var m seam.DAGHoldMutation
		if json.Unmarshal([]byte(savedJSON), &m) != nil {
			return seam.DAGHoldMutation{}, invalid("hold_command_corrupt", "The saved hold command is invalid.")
		}
		m.Replayed = true
		return m, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return seam.DAGHoldMutation{}, err
	}
	if err = s.conversations.ValidateEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	var revision int64
	if revision, err = s.revision(ctx, tx); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	m := seam.DAGHoldMutation{SchemaVersion: seam.DAGHoldMutationSchema, CommandID: cmd.CommandID, TraceID: cmd.TraceID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: cmd.ExpectedAttemptID, HoldID: cmd.HoldID}
	m.Revision = revision
	rows, _, _, readErr := s.readHoldRows(ctx, tx, principal, "", 0, 1, true, cmd.HoldID)
	var snap seam.DAGHoldSnapshot
	if readErr == nil && len(rows) == 1 {
		snap = rows[0]
		m.HoldGeneration = snap.Generation
	}
	refusal := func(e error) (seam.DAGHoldMutation, error) {
		m.Applied = false
		m.Disposition = "refused"
		m.Error = holdTyped(e)
		return s.saveHoldCommand(ctx, tx, principal, cmd, rawDigestValue, raw, m)
	}
	if readErr != nil {
		return seam.DAGHoldMutation{}, readErr
	}
	if len(rows) != 1 {
		return refusal(invalid("hold_missing", "The worker hold is unavailable."))
	}
	var currentAttempt, attemptState string
	var cancelRequested int
	if err = tx.QueryRow(ctx, "SELECT t.current_attempt_id,a.state,a.cancel_requested FROM dag_tasks t JOIN dag_attempts a ON a.attempt_id=t.current_attempt_id WHERE t.task_id=?", string(snap.TaskID)).Scan(&currentAttempt, &attemptState, &cancelRequested); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if currentAttempt != string(snap.AttemptID) {
		return refusal(conflict("attempt_stale", "The hold attempt is no longer current."))
	}
	if terminalAttempt(attemptState) {
		return refusal(conflict("attempt_terminal", "The attempt is already terminal."))
	}
	if cancelRequested != 0 {
		return refusal(conflict("attempt_cancel_requested", "The attempt is already cancelling."))
	}
	if snap.RunID != cmd.RunID || snap.TaskID != cmd.TaskID || snap.AttemptID != cmd.ExpectedAttemptID {
		return refusal(conflict("hold_target_stale", "The hold target is stale."))
	}
	if snap.Generation != cmd.ExpectedHoldGeneration {
		return refusal(conflict("hold_generation_stale", "The hold generation is stale."))
	}
	// The selected hold and its current attempt are the transaction boundary.
	// Other DAG activity and unrelated configuration edits cannot retarget it.
	if cmd.Action != "cancel" && !workerWaiting(s, snap.OperationID, snap.ToolCallID) {
		return refusal(held("worker_not_waiting", "The parked worker is no longer available."))
	}
	if cmd.Action != "cancel" && snap.State != holdOpen {
		return refusal(conflict("hold_state_stale", "The hold is no longer open."))
	}
	if cmd.Action == "cancel" && (snap.State != holdOpen && snap.State != holdRuled) {
		return refusal(conflict("hold_state_stale", "The hold is no longer cancellable."))
	}
	if cmd.Action == "approve_proposal" && (snap.Proposal == nil || snap.Proposal.ProposalID != cmd.ProposalID) {
		return refusal(invalid("proposal_mismatch", "The approval does not name the stored proposal."))
	}
	if cmd.Action == "cancel" {
		var terminal int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM dag_results WHERE attempt_id=? AND outcome IN ('completed','failed','cancelled','interrupted')", string(snap.AttemptID)).Scan(&terminal); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		if terminal != 0 {
			return refusal(conflict("attempt_terminal", "The attempt already has a terminal result."))
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_attempts SET cancel_requested=1 WHERE attempt_id=? AND cancel_requested=0", string(snap.AttemptID)); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO dag_cancels(command_id,run_id,task_id,attempt_id,work_origin_id,created_at) VALUES(?,?,?,?,?,?)`, string(cmd.CommandID), string(snap.RunID), string(snap.TaskID), string(snap.AttemptID), string(snap.WorkOriginID), now()); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_holds SET state=?,generation=generation+1,updated_at=? WHERE hold_id=?", holdCancel, now(), string(cmd.HoldID)); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		m.Applied = true
		m.Disposition = holdCancel
		m.HoldGeneration = snap.Generation + 1
		m.Revision, err = s.bump(ctx, tx)
		if err != nil {
			return seam.DAGHoldMutation{}, err
		}
		if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(snap.RunID)); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		if err = s.appendLog(ctx, tx, snap.RunID, "worker_hold_cancel_requested", string(snap.TaskID), string(snap.AttemptID), "operator_cancel"); err != nil {
			return seam.DAGHoldMutation{}, err
		}
		return s.saveHoldCommand(ctx, tx, principal, cmd, rawDigestValue, raw, m)
	}
	m.RulingID = seam.NewOpaqueID()
	actionReply := cmd.Reply
	if cmd.Action == "approve_proposal" {
		actionReply = snap.Proposal.Resolution
	}
	created := now()
	if _, err = tx.Exec(ctx, `INSERT INTO dag_hold_rulings(hold_id,ruling_id,receipt_id,command_id,action,reply,proposal_id,created_at) VALUES(?,?,?,?,?,?,?,?)`, string(cmd.HoldID), string(m.RulingID), string(m.ReceiptID), string(cmd.CommandID), cmd.Action, actionReply, string(cmd.ProposalID), created); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_holds SET state=?,generation=generation+1,updated_at=? WHERE hold_id=?", holdRuled, created, string(cmd.HoldID)); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	m.Applied = true
	m.Disposition = "ruling_recorded"
	m.HoldGeneration = snap.Generation + 1
	m.Revision, err = s.bump(ctx, tx)
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE dag_runs SET revision=revision+1 WHERE run_id=?", string(snap.RunID)); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if err = s.appendLog(ctx, tx, snap.RunID, "worker_hold_ruled", string(snap.TaskID), string(snap.AttemptID), "ruling_recorded"); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	return s.saveHoldCommand(ctx, tx, principal, cmd, rawDigestValue, raw, m)
}
