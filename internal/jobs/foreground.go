package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const detachAction = "detach"

var _ seam.ForegroundJobRepository = (*Store)(nil)

func (s *Store) AdmitForeground(ctx context.Context, intent seam.JobStartIntent, foreground seam.JobForegroundIntent) (seam.JobForegroundAdmission, error) {
	if err := validateIntent(intent); err != nil {
		return seam.JobForegroundAdmission{}, err
	}
	if err := validateForeground(intent, foreground); err != nil {
		return seam.JobForegroundAdmission{}, err
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("begin foreground admission", err)
	}
	defer tx.Rollback()
	key := replayKey(intent.Producer)
	var priorRaw string
	err = tx.QueryRow(ctx, `SELECT record_json FROM command_jobs WHERE replay_key=?`, key).Scan(&priorRaw)
	if err == nil {
		var prior seam.JobRecord
		if decode(priorRaw, &prior) != nil {
			return seam.JobForegroundAdmission{}, safeDBError("decode foreground replay", errors.New("invalid persisted job record"))
		}
		if prior.RequestDigest != intent.RequestDigest || producerDigest(prior.Producer) != producerDigest(intent.Producer) {
			return seam.JobForegroundAdmission{}, jobErr(seam.CodeJobConflict, "foreground replay key was reused with different semantics")
		}
		waiter, readErr := loadWaiterForJob(ctx, tx, prior.JobTarget, "")
		if readErr != nil {
			return seam.JobForegroundAdmission{}, readErr
		}
		if !sameForegroundIntent(waiter.JobForegroundIntent, foreground) {
			return seam.JobForegroundAdmission{}, jobErr(seam.CodeJobConflict, "foreground replay changed parent or deadline")
		}
		_ = tx.Rollback()
		return seam.JobForegroundAdmission{JobAdmission: seam.JobAdmission{Job: prior, Replayed: true}, Waiter: waiter}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.JobForegroundAdmission{}, safeDBError("lookup foreground replay", err)
	}
	var records, active int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM command_jobs`).Scan(&records); err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("count retained jobs", err)
	}
	if records >= seam.JobMaxRecords {
		return seam.JobForegroundAdmission{}, jobErr(seam.CodeJobCapacity, "retained command-job capacity is full")
	}
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM command_jobs WHERE state IN ('accepted','starting','running')`).Scan(&active); err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("count active jobs", err)
	}
	if active >= seam.JobMaxActive {
		return seam.JobForegroundAdmission{}, jobErr(seam.CodeJobCapacity, "active command-job capacity is full")
	}
	created := now()
	record := seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.NewOpaqueID(), JobAttemptID: seam.NewOpaqueID()}, JobStartIntent: intent, ReceiptID: seam.NewOpaqueID(), State: seam.JobAccepted, CreatedAt: created, UpdatedAt: created}
	recordRaw, err := encode(record)
	if err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("encode foreground job", err)
	}
	producerRaw, err := encode(record.Producer)
	if err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("encode foreground producer", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO command_jobs(job_id,job_attempt_id,principal_id,host_id,replay_key,request_digest,producer_json,record_json,state,outcome,control_revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, record.JobID, record.JobAttemptID, record.Producer.PrincipalID, record.Producer.HostID, key, record.RequestDigest, producerRaw, recordRaw, record.State, "", record.ControlRevision, created.UTC().Format(time.RFC3339Nano), record.UpdatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("persist foreground job", err)
	}
	waiter := seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: record.JobTarget, WaiterID: seam.NewOpaqueID()}, Revision: 1}, JobForegroundIntent: foreground, State: seam.JobWaiterAttached, CreatedAt: created}
	if err = insertWaiter(ctx, tx, waiter, record.Producer.PrincipalID); err != nil {
		return seam.JobForegroundAdmission{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobForegroundAdmission{}, safeDBError("commit foreground admission", err)
	}
	s.logState(record, "foreground-admitted")
	return seam.JobForegroundAdmission{JobAdmission: seam.JobAdmission{Job: record}, Waiter: waiter}, nil
}

func validateForeground(intent seam.JobStartIntent, foreground seam.JobForegroundIntent) error {
	p := foreground.Parent
	if p.OperationID == "" || p.CommandID == "" || p.ReceiptID == "" || p.UsageAttemptID == "" || p.Conversation.ConversationID == "" || p.Conversation.StandingAgentID == "" ||
		!validForegroundSelection(p) || p.ConfigRevision.IsZero() {
		return jobErr(seam.CodeJobInvalid, "foreground parent provenance is incomplete")
	}
	if p.OperationID != intent.Producer.OperationID || p.Conversation.ConversationID != intent.Producer.ConversationID || p.Conversation.StandingAgentID != intent.Producer.StandingAgentID || p.UsageAttemptID != intent.Producer.UsageAttemptID {
		return jobErr(seam.CodeJobConflict, "foreground parent does not match producer provenance")
	}
	if foreground.ExecutionDeadline.IsZero() || foreground.ExecutionTimeout < 0 {
		return jobErr(seam.CodeJobInvalid, "foreground execution deadline is required")
	}
	if foreground.ExecutionTimeout > 0 && foreground.ExecutionDeadline.After(time.Now().UTC().Add(foreground.ExecutionTimeout)) {
		return jobErr(seam.CodeJobInvalid, "foreground deadline exceeds accepted execution timeout")
	}
	if !foreground.ParentDeadline.IsZero() && foreground.ExecutionDeadline.After(foreground.ParentDeadline) {
		return jobErr(seam.CodeJobInvalid, "foreground deadline exceeds accepted parent deadline")
	}
	return nil
}

func validForegroundSelection(p seam.JobParent) bool {
	if p.RouteModel == nil {
		return p.Binding.ModelBindingID != ""
	}
	return p.Binding == (seam.WorkBindingIntent{}) && p.RouteModel.RouteModelIntent.Complete() &&
		p.RouteModel.ProvenanceValid() && p.RouteModel.ConfigurationRevision > 0 &&
		p.ConfigRevision.String() == strconv.FormatUint(p.RouteModel.ConfigurationRevision, 10)
}

func sameForegroundIntent(saved, incoming seam.JobForegroundIntent) bool {
	if !sameJSON(saved.Parent, incoming.Parent) || saved.ExecutionTimeout != incoming.ExecutionTimeout || !saved.ParentDeadline.Equal(incoming.ParentDeadline) {
		return false
	}
	return saved.ExecutionTimeout > 0 || saved.ExecutionDeadline.Equal(incoming.ExecutionDeadline)
}

func insertWaiter(ctx context.Context, tx *ledger.WriteTx, waiter seam.JobWaiter, principal seam.OpaqueID) error {
	raw, err := encode(waiter)
	if err != nil {
		return safeDBError("encode foreground waiter", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO command_job_waiters(job_id,job_attempt_id,waiter_id,principal_id,operation_id,revision,state,waiter_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, waiter.JobID, waiter.JobAttemptID, waiter.WaiterID, principal, waiter.Parent.OperationID, waiter.Revision, waiter.State, raw, waiter.CreatedAt.UTC().Format(time.RFC3339Nano), waiter.CreatedAt.UTC().Format(time.RFC3339Nano))
	return safeDBError("persist foreground waiter", err)
}

func loadWaiterForJob(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, target seam.JobTarget, waiterID seam.OpaqueID) (seam.JobWaiter, error) {
	query, args := `SELECT waiter_json FROM command_job_waiters WHERE job_id=? AND job_attempt_id=?`, []any{target.JobID, target.JobAttemptID}
	if waiterID != "" {
		query += ` AND waiter_id=?`
		args = append(args, waiterID)
	}
	var raw string
	if err := tx.QueryRow(ctx, query, args...).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seam.JobWaiter{}, jobErr(seam.CodeJobMissing, "foreground waiter was not found")
		}
		return seam.JobWaiter{}, safeDBError("read foreground waiter", err)
	}
	var waiter seam.JobWaiter
	if err := decode(raw, &waiter); err != nil {
		return seam.JobWaiter{}, safeDBError("decode foreground waiter", err)
	}
	return waiter, nil
}

func putWaiter(ctx context.Context, tx *ledger.WriteTx, waiter seam.JobWaiter) error {
	raw, err := encode(waiter)
	if err != nil {
		return safeDBError("encode foreground waiter update", err)
	}
	_, err = tx.Exec(ctx, `UPDATE command_job_waiters SET revision=?,state=?,waiter_json=?,updated_at=? WHERE job_id=? AND job_attempt_id=? AND waiter_id=?`, waiter.Revision, waiter.State, raw, now().UTC().Format(time.RFC3339Nano), waiter.JobID, waiter.JobAttemptID, waiter.WaiterID)
	return safeDBError("update foreground waiter", err)
}

func (s *Store) ReadWaiter(ctx context.Context, target seam.JobWaiterIdentity) (seam.JobWaiter, error) {
	if err := validateWaiterIdentity(target); err != nil {
		return seam.JobWaiter{}, err
	}
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobWaiter{}, safeDBError("begin foreground waiter read", err)
	}
	defer tx.Close()
	return loadWaiterForJob(ctx, tx, target.JobTarget, target.WaiterID)
}

func validateWaiterIdentity(target seam.JobWaiterIdentity) error {
	if err := validateTarget(target.JobTarget); err != nil {
		return err
	}
	if target.WaiterID == "" {
		return jobErr(seam.CodeJobInvalid, "foreground waiter identity is incomplete")
	}
	return nil
}

func (s *Store) ListWaiters(ctx context.Context, principal, operation seam.OpaqueID) ([]seam.JobWaiter, error) {
	if principal == "" || operation == "" {
		return nil, jobErr(seam.CodeJobInvalid, "foreground waiter scope is incomplete")
	}
	tx, err := s.read(ctx)
	if err != nil {
		return nil, safeDBError("begin foreground waiter list", err)
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT waiter_json FROM command_job_waiters WHERE principal_id=? AND operation_id=? AND state IN (?,?) ORDER BY updated_at ASC, waiter_id ASC LIMIT ?`, principal, operation, seam.JobWaiterAttached, seam.JobWaiterTransferred, seam.JobMaxActive)
	if err != nil {
		return nil, safeDBError("read foreground waiters", err)
	}
	defer rows.Close()
	waiters := make([]seam.JobWaiter, 0)
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, safeDBError("scan foreground waiter", err)
		}
		var waiter seam.JobWaiter
		if err = decode(raw, &waiter); err != nil {
			return nil, safeDBError("decode foreground waiter list", err)
		}
		waiters = append(waiters, waiter)
	}
	return waiters, safeDBError("read foreground waiter list", rows.Err())
}

func stableFenceID(target seam.JobWaiterIdentity, reason string) seam.OpaqueID {
	h := sha256.Sum256([]byte(string(target.WaiterID) + "\x00" + reason))
	return seam.OpaqueID(hex.EncodeToString(h[:16]))
}

func sameJSON(left, right any) bool {
	a, errA := encode(left)
	b, errB := encode(right)
	return errA == nil && errB == nil && a == b
}
