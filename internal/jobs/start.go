package jobs

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Admit(ctx context.Context, intent seam.JobStartIntent) (seam.JobAdmission, error) {
	if err := validateIntent(intent); err != nil {
		return seam.JobAdmission{}, err
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobAdmission{}, safeDBError("begin job admission", err)
	}
	defer tx.Rollback()
	key := replayKey(intent.Producer)
	var priorRaw string
	err = tx.QueryRow(ctx, `SELECT record_json FROM command_jobs WHERE replay_key=?`, key).Scan(&priorRaw)
	if err == nil {
		var prior seam.JobRecord
		if decode(priorRaw, &prior) != nil {
			return seam.JobAdmission{}, safeDBError("decode replayed job", errors.New("invalid persisted job record"))
		}
		if prior.RequestDigest != intent.RequestDigest || producerDigest(prior.Producer) != producerDigest(intent.Producer) {
			return seam.JobAdmission{}, jobErr(seam.CodeJobConflict, "job replay key was reused with different semantics")
		}
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			return seam.JobAdmission{}, safeDBError("close replay transaction", err)
		}
		s.logState(prior, "admission-replayed")
		return seam.JobAdmission{Job: prior, Replayed: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.JobAdmission{}, safeDBError("lookup job replay", err)
	}
	var records, active int
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM command_jobs`).Scan(&records); err != nil {
		return seam.JobAdmission{}, safeDBError("count retained jobs", err)
	}
	if records >= seam.JobMaxRecords {
		return seam.JobAdmission{}, jobErr(seam.CodeJobCapacity, "retained command-job capacity is full")
	}
	if err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM command_jobs WHERE state IN ('accepted','starting','running')`).Scan(&active); err != nil {
		return seam.JobAdmission{}, safeDBError("count active jobs", err)
	}
	if active >= seam.JobMaxActive {
		return seam.JobAdmission{}, jobErr(seam.CodeJobCapacity, "active command-job capacity is full")
	}
	created := now()
	record := seam.JobRecord{
		JobTarget:      seam.JobTarget{JobID: seam.NewOpaqueID(), JobAttemptID: seam.NewOpaqueID()},
		JobStartIntent: intent,
		ReceiptID:      seam.NewOpaqueID(), State: seam.JobAccepted,
		CreatedAt: created, UpdatedAt: created,
	}
	recordRaw, err := encode(record)
	if err != nil {
		return seam.JobAdmission{}, safeDBError("encode admitted job", err)
	}
	producerRaw, err := encode(record.Producer)
	if err != nil {
		return seam.JobAdmission{}, safeDBError("encode admitted producer", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO command_jobs(job_id,job_attempt_id,principal_id,host_id,replay_key,request_digest,producer_json,record_json,state,outcome,control_revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		record.JobID, record.JobAttemptID, record.Producer.PrincipalID, record.Producer.HostID,
		key, record.RequestDigest, producerRaw, recordRaw, record.State, "", record.ControlRevision,
		record.CreatedAt.UTC().Format(time.RFC3339Nano), record.UpdatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
		return seam.JobAdmission{}, safeDBError("persist job admission", err)
	}
	if err = tx.Commit(); err != nil {
		return seam.JobAdmission{}, safeDBError("commit job admission", err)
	}
	s.logState(record, "admitted")
	return seam.JobAdmission{Job: record}, nil
}

func (s *Store) BeginLaunch(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobRecord{}, safeDBError("begin launch transaction", err)
	}
	defer tx.Rollback()
	record, err := loadJob(ctx, tx, target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job launch owner does not match admission owner")
	}
	if record.State != seam.JobAccepted {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job launch was already claimed or settled")
	}
	if record.CancelRequested || record.ShutdownRequested {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job launch was cancelled before process creation")
	}
	record.State, record.UpdatedAt = seam.JobStarting, now()
	record.ControlRevision++
	if err = putJob(ctx, tx, record); err != nil {
		return seam.JobRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobRecord{}, safeDBError("commit launch claim", err)
	}
	s.logState(record, "launch-claimed")
	return record, nil
}

func (s *Store) MarkRunning(ctx context.Context, target seam.JobTarget, owner, process seam.HostProcessIdentity) (seam.JobRecord, error) {
	if err := validateTarget(target); err != nil {
		return seam.JobRecord{}, err
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobRecord{}, safeDBError("begin running transaction", err)
	}
	defer tx.Rollback()
	record, err := loadJob(ctx, tx, target)
	if err != nil {
		return seam.JobRecord{}, err
	}
	if !sameOwner(record.Owner, owner) {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "job running owner does not match admission owner")
	}
	if record.State == seam.JobTerminal {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job is already terminal")
	}
	if record.State != seam.JobStarting && record.State != seam.JobRunning {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job is not launchable")
	}
	if record.Process != nil {
		if !sameOwner(*record.Process, process) {
			return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job process incarnation changed")
		}
		return record, nil
	}
	record.Process = &process
	record.State, record.UpdatedAt = seam.JobRunning, now()
	record.ControlRevision++
	if err = putJob(ctx, tx, record); err != nil {
		return seam.JobRecord{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobRecord{}, safeDBError("commit running state", err)
	}
	s.logState(record, "running")
	return record, nil
}
