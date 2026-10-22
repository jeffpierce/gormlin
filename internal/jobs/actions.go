package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AdmitCancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	if err := validateCancel(command); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	key, err := cancelKey(command)
	if err != nil {
		return seam.JobCancelAdmission{}, safeDBError("digest cancel command", err)
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobCancelAdmission{}, safeDBError("begin cancel admission", err)
	}
	defer tx.Rollback()
	// Exact action replay is intentionally checked before target state and
	// revision validation. Endpoint incarnation is retained in the receipt but
	// is absent from key, so a reconnect can replay its original action.
	var admissionRaw, stateRaw string
	err = tx.QueryRow(ctx, `SELECT admission_json,state_json FROM command_job_actions WHERE principal_id=? AND command_id=?`, command.Actor.Endpoint.PrincipalID, command.CommandID).Scan(&admissionRaw, &stateRaw)
	if err == nil {
		var action seam.JobAction
		if decode(stateRaw, &action) != nil {
			return seam.JobCancelAdmission{}, safeDBError("decode cancel replay", errors.New("invalid persisted action state"))
		}
		if actionKeyFromReceipt(action.Receipt) != key {
			return seam.JobCancelAdmission{}, jobErr(seam.CodeJobConflict, "cancel command ID was reused with different semantics")
		}
		job, loadErr := loadJob(ctx, tx, action.Receipt.JobTarget)
		if loadErr != nil {
			return seam.JobCancelAdmission{}, loadErr
		}
		_ = tx.Rollback()
		return seam.JobCancelAdmission{Job: job, Action: action, Replayed: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.JobCancelAdmission{}, safeDBError("lookup cancel replay", err)
	}
	job, err := loadJob(ctx, tx, command.JobTarget)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	if job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID || job.Producer.HostID != command.Actor.Endpoint.HostID {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobDenied, "cancel actor is not the job producer host")
	}
	if job.State != seam.JobTerminal && command.ExpectedRevision != job.ControlRevision {
		return seam.JobCancelAdmission{}, jobErr(seam.CodeJobStale, "cancel control revision is stale")
	}
	if err = checkActionCapacity(ctx, tx, job.JobTarget); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	admittedRevision := job.ControlRevision
	if job.State != seam.JobTerminal && !job.CancelRequested {
		job.CancelRequested = true
		job.ControlRevision++
		admittedRevision = job.ControlRevision
	}
	state := seam.JobActionAdmitted
	if job.State == seam.JobTerminal {
		state = seam.JobActionCompleted
	}
	created := now()
	receipt := seam.JobActionReceipt{
		JobTarget: job.JobTarget, CommandID: command.CommandID,
		ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), Actor: command.Actor,
		ExpectedRevision: command.ExpectedRevision, AdmittedRevision: admittedRevision,
		CreatedAt: created,
	}
	action := seam.JobAction{Receipt: receipt, State: state, UpdatedAt: created}
	if state == seam.JobActionCompleted {
		action.ReasonCode = "terminal_before_cancel"
	}
	actionRaw, err := encode(action)
	if err != nil {
		return seam.JobCancelAdmission{}, safeDBError("encode cancel action", err)
	}
	admissionRaw, err = encode(receipt)
	if err != nil {
		return seam.JobCancelAdmission{}, safeDBError("encode cancel receipt", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO command_job_actions(receipt_id,job_id,job_attempt_id,principal_id,command_id,action_key,admission_json,state_json,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		receipt.ReceiptID, job.JobID, job.JobAttemptID, command.Actor.Endpoint.PrincipalID,
		command.CommandID, key, admissionRaw, actionRaw, action.State, created.UTC().Format(time.RFC3339Nano), created.UTC().Format(time.RFC3339Nano)); err != nil {
		return seam.JobCancelAdmission{}, safeDBError("persist cancel admission", err)
	}
	if job.State != seam.JobTerminal && job.CancelRequested {
		if err = putJob(ctx, tx, job); err != nil {
			return seam.JobCancelAdmission{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return seam.JobCancelAdmission{}, safeDBError("commit cancel admission", err)
	}
	s.logState(job, "cancel-admitted")
	return seam.JobCancelAdmission{Job: job, Action: action}, nil
}

func actionKeyFromReceipt(r seam.JobActionReceipt) string {
	command := seam.JobCancelCommand{JobTarget: r.JobTarget, CommandID: r.CommandID, ExpectedRevision: r.ExpectedRevision, Actor: r.Actor}
	key, _ := cancelKey(command)
	return key
}

func (s *Store) SetAction(ctx context.Context, target seam.JobTarget, commandID seam.OpaqueID, owner seam.HostProcessIdentity, state seam.JobActionState, reason string) (seam.JobAction, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobAction{}, err
	}
	if commandID == "" || !validActionState(state) {
		return seam.JobAction{}, jobErr(seam.CodeJobInvalid, "job action identity or state is invalid")
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobAction{}, safeDBError("begin action progress", err)
	}
	defer tx.Rollback()
	job, err := loadJob(ctx, tx, target)
	if err != nil {
		return seam.JobAction{}, err
	}
	if !sameOwner(job.Owner, owner) {
		return seam.JobAction{}, jobErr(seam.CodeJobDenied, "job action owner does not match admission owner")
	}
	var raw string
	if err = tx.QueryRow(ctx, `SELECT state_json FROM command_job_actions WHERE job_id=? AND job_attempt_id=? AND command_id=?`, target.JobID, target.JobAttemptID, commandID).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seam.JobAction{}, jobErr(seam.CodeJobMissing, "job action was not found")
		}
		return seam.JobAction{}, safeDBError("read action progress", err)
	}
	var action seam.JobAction
	if err = decode(raw, &action); err != nil {
		return seam.JobAction{}, safeDBError("decode action progress", err)
	}
	if !actionTransition(action.State, state) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "job action state transition is not allowed")
	}
	if action.State == state && action.ReasonCode == reason {
		_ = tx.Rollback()
		return action, nil
	}
	if actionFinal(action.State) {
		return seam.JobAction{}, jobErr(seam.CodeJobConflict, "completed job action progress is immutable")
	}
	action.State, action.ReasonCode, action.UpdatedAt = state, reason, now()
	updated, err := encode(action)
	if err != nil {
		return seam.JobAction{}, safeDBError("encode action progress", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE command_job_actions SET state_json=?,state=?,updated_at=? WHERE receipt_id=?`, updated, state, action.UpdatedAt, action.Receipt.ReceiptID); err != nil {
		return seam.JobAction{}, safeDBError("persist action progress", err)
	}
	if err = tx.Commit(); err != nil {
		return seam.JobAction{}, safeDBError("commit action progress", err)
	}
	s.log.Info("job action progress receipt", "receipt", true, "job_id", target.JobID,
		"job_attempt_id", target.JobAttemptID, "command_id", commandID, "state", state)
	return action, nil
}

func (s *Store) Actions(ctx context.Context, target seam.JobTarget) ([]seam.JobAction, error) {
	if err := validateTarget(target); err != nil {
		return nil, err
	}
	tx, err := s.read(ctx)
	if err != nil {
		return nil, safeDBError("begin actions read", err)
	}
	defer tx.Close()
	if _, err = loadJob(ctx, tx, target); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT state_json FROM command_job_actions WHERE job_id=? AND job_attempt_id=? ORDER BY created_at ASC, receipt_id ASC LIMIT ?`, target.JobID, target.JobAttemptID, seam.JobMaxActionsPerJob+2)
	if err != nil {
		return nil, safeDBError("read actions", err)
	}
	defer rows.Close()
	actions := make([]seam.JobAction, 0, seam.JobMaxActionsPerJob+2)
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, safeDBError("scan action", err)
		}
		var action seam.JobAction
		if err = decode(raw, &action); err != nil {
			return nil, safeDBError("decode action", err)
		}
		actions = append(actions, action)
	}
	if err = rows.Err(); err != nil {
		return nil, safeDBError("read action rows", err)
	}
	return actions, nil
}
