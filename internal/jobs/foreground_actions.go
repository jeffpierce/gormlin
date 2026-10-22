package jobs

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) TransferWaiter(ctx context.Context, command seam.JobDetachCommand, owner seam.HostProcessIdentity) (seam.JobDetachAdmission, error) {
	if err := validateDetach(command); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	key := detachKey(command)
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobDetachAdmission{}, safeDBError("begin detach admission", err)
	}
	defer tx.Rollback()
	if replay, found, replayErr := s.replayDetach(ctx, tx, command, key); found || replayErr != nil {
		if replayErr != nil {
			return seam.JobDetachAdmission{}, replayErr
		}
		if !sameOwner(replay.Job.Owner, owner) {
			return seam.JobDetachAdmission{}, jobErr(seam.CodeJobDenied, "detach replay owner does not match job admission")
		}
		_ = tx.Rollback()
		return replay, nil
	}
	job, err := loadJob(ctx, tx, command.Target.JobTarget)
	if err != nil {
		return seam.JobDetachAdmission{}, err
	}
	if !sameOwner(job.Owner, owner) || job.Producer.PrincipalID != command.Actor.Endpoint.PrincipalID || job.Producer.HostID != command.Actor.Endpoint.HostID {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobDenied, "detach actor or owner does not match job admission")
	}
	waiter, err := loadWaiterForJob(ctx, tx, command.Target.JobTarget, command.Target.WaiterID)
	if err != nil {
		return seam.JobDetachAdmission{}, err
	}
	if job.State == seam.JobTerminal || waiter.State == seam.JobWaiterTerminal {
		if err = checkActionCapacity(ctx, tx, job.JobTarget); err != nil {
			return seam.JobDetachAdmission{}, err
		}
		action := newDetachAction(command, job, seam.JobActionCompletedBeforeDetach, "terminal_before_detach")
		if err = insertAction(ctx, tx, action, key); err != nil {
			return seam.JobDetachAdmission{}, err
		}
		if err = tx.Commit(); err != nil {
			return seam.JobDetachAdmission{}, safeDBError("commit completed-before-detach", err)
		}
		return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: action}, nil
	}
	if waiter.State != seam.JobWaiterAttached {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobConflict, "foreground waiter is already transferred")
	}
	if waiter.Revision != command.Target.Revision {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobStale, "detach waiter revision is stale")
	}
	if job.CancelRequested || job.ShutdownRequested {
		return seam.JobDetachAdmission{}, jobErr(seam.CodeJobDenied, "job cancellation or shutdown already fences detach")
	}
	if err = checkActionCapacity(ctx, tx, job.JobTarget); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	created := now()
	waiter.State, waiter.TransferCommandID, waiter.TransferReceiptID = seam.JobWaiterTransferred, command.CommandID, seam.NewOpaqueID()
	waiter.TransferredAt, waiter.Revision = created, waiter.Revision+1
	action := newDetachAction(command, job, seam.JobActionDetached, "waiter_transferred")
	action.Receipt.ReceiptID = waiter.TransferReceiptID
	if err = insertAction(ctx, tx, action, key); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	if err = putWaiter(ctx, tx, waiter); err != nil {
		return seam.JobDetachAdmission{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobDetachAdmission{}, safeDBError("commit waiter transfer", err)
	}
	return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: action}, nil
}

func validateDetach(command seam.JobDetachCommand) error {
	if err := validateWaiterIdentity(command.Target.JobWaiterIdentity); err != nil {
		return err
	}
	if command.CommandID == "" || command.Actor.Endpoint.PrincipalID == "" || command.Actor.Endpoint.HostID == "" {
		return jobErr(seam.CodeJobInvalid, "detach command identity is incomplete")
	}
	if command.Target.Revision < 1 {
		return jobErr(seam.CodeJobInvalid, "detach waiter revision is invalid")
	}
	return nil
}

func detachKey(command seam.JobDetachCommand) string {
	return string(command.Target.JobID) + "\x00" + string(command.Target.JobAttemptID) + "\x00" + string(command.Target.WaiterID) + "\x00" + strconv.FormatInt(command.Target.Revision, 10) + "\x00" + string(command.Actor.Endpoint.PrincipalID) + "\x00" + string(command.Actor.Endpoint.HostID)
}

func newDetachAction(command seam.JobDetachCommand, job seam.JobRecord, state seam.JobActionState, reason string) seam.JobAction {
	created := now()
	return seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, Action: detachAction, Waiter: &command.Target, CommandID: command.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), Actor: command.Actor, ExpectedRevision: command.Target.Revision, AdmittedRevision: job.ControlRevision, CreatedAt: created}, State: state, ReasonCode: reason, UpdatedAt: created}
}

func insertAction(ctx context.Context, tx *ledger.WriteTx, action seam.JobAction, key string) error {
	admission, err := encode(action.Receipt)
	if err != nil {
		return safeDBError("encode job action receipt", err)
	}
	state, err := encode(action)
	if err != nil {
		return safeDBError("encode job action", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO command_job_actions(receipt_id,job_id,job_attempt_id,principal_id,command_id,action_key,admission_json,state_json,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, action.Receipt.ReceiptID, action.Receipt.JobID, action.Receipt.JobAttemptID, action.Receipt.Actor.Endpoint.PrincipalID, action.Receipt.CommandID, key, admission, state, action.State, action.Receipt.CreatedAt.UTC().Format(time.RFC3339Nano), action.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return safeDBError("persist job action", err)
}

func (s *Store) replayDetach(ctx context.Context, tx *ledger.WriteTx, command seam.JobDetachCommand, key string) (seam.JobDetachAdmission, bool, error) {
	var actionKey, raw string
	err := tx.QueryRow(ctx, `SELECT action_key,state_json FROM command_job_actions WHERE principal_id=? AND command_id=?`, command.Actor.Endpoint.PrincipalID, command.CommandID).Scan(&actionKey, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.JobDetachAdmission{}, false, nil
	}
	if err != nil {
		return seam.JobDetachAdmission{}, false, safeDBError("lookup detach replay", err)
	}
	if actionKey != key {
		return seam.JobDetachAdmission{}, false, jobErr(seam.CodeJobConflict, "detach command ID was reused with different semantics")
	}
	var action seam.JobAction
	if err = decode(raw, &action); err != nil || action.Receipt.Action != detachAction {
		return seam.JobDetachAdmission{}, false, safeDBError("decode detach replay", errors.New("invalid persisted detach action"))
	}
	job, err := loadJob(ctx, tx, action.Receipt.JobTarget)
	if err != nil {
		return seam.JobDetachAdmission{}, false, err
	}
	if action.Receipt.Waiter == nil {
		return seam.JobDetachAdmission{}, false, safeDBError("decode detach replay", errors.New("detach action omitted waiter target"))
	}
	waiter, err := loadWaiterForJob(ctx, tx, job.JobTarget, action.Receipt.Waiter.WaiterID)
	if err != nil {
		return seam.JobDetachAdmission{}, false, err
	}
	return seam.JobDetachAdmission{Job: job, Waiter: waiter, Action: action, Replayed: true}, true, nil
}

func checkActionCapacity(ctx context.Context, tx *ledger.WriteTx, target seam.JobTarget) error {
	waiter, found, err := loadWaiterOptional(ctx, tx, target)
	if err != nil {
		return err
	}
	var count int
	query := `SELECT COUNT(*) FROM command_job_actions WHERE job_id=? AND job_attempt_id=?`
	args := []any{target.JobID, target.JobAttemptID}
	if found {
		query += ` AND command_id NOT IN (?,?)`
		args = append(args, stableFenceID(waiter.JobWaiterIdentity, seam.JobFenceParentCancelled), stableFenceID(waiter.JobWaiterIdentity, seam.JobFenceExecutionDeadline))
	}
	if err := tx.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		return safeDBError("count job actions", err)
	}
	if count >= seam.JobMaxActionsPerJob {
		return jobErr(seam.CodeJobCapacity, "job action capacity is full")
	}
	return nil
}

// Fence rows have two reserved internal slots per waiter. External cancel and
// control actions remain bounded at JobMaxActionsPerJob without allowing the
// original parent deadline to be defeated by a full external action journal.
func checkFenceCapacity(ctx context.Context, tx *ledger.WriteTx, target seam.JobTarget, waiter seam.JobWaiterIdentity) error {
	var count int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM command_job_actions WHERE job_id=? AND job_attempt_id=?`, target.JobID, target.JobAttemptID).Scan(&count); err != nil {
		return safeDBError("count job actions for fence", err)
	}
	// The two canonical fence IDs have reserved slots beyond the external
	// action bound. Replay was checked by the caller, so this call may admit
	// one new internal row while retaining a hard total bound of 32+2.
	if count >= seam.JobMaxActionsPerJob+2 {
		return jobErr(seam.CodeJobCapacity, "job action capacity including internal fences is full")
	}
	return nil
}
