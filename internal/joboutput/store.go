package joboutput

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Error struct {
	Code    seam.Code
	Message string
}

func (e *Error) JobErrorCode() seam.Code { return e.Code }

func (e *Error) Error() string {
	if e == nil {
		return string(seam.CodeJobInvalid)
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

func outputErr(code seam.Code, message string) error { return &Error{Code: code, Message: message} }

type Store struct {
	ledger  *ledger.Ledger
	objects objects.Store
	jobs    seam.JobRepository
	log     *slog.Logger
}

var _ seam.JobOutputRepository = (*Store)(nil)

func NewStore(l *ledger.Ledger, objectStore objects.Store, jobs seam.JobRepository, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, objects: objectStore, jobs: jobs, log: log.With("module", "jobs", "component", "output")}
}

func (s *Store) write(ctx context.Context) (*ledger.WriteTx, error) {
	if s == nil || s.ledger == nil {
		return nil, outputErr(seam.CodeJobInvalid, "output ledger is unavailable")
	}
	return s.ledger.BeginWrite(ctx)
}

func (s *Store) read(ctx context.Context) (*ledger.ReadTx, error) {
	if s == nil || s.ledger == nil {
		return nil, outputErr(seam.CodeJobInvalid, "output ledger is unavailable")
	}
	return s.ledger.BeginRead(ctx)
}

func validTarget(target seam.JobTarget) bool {
	return target.JobID != "" && target.JobAttemptID != ""
}

func sameIdentity(a, b seam.HostProcessIdentity) bool {
	return a.MachineID != "" && a.MachineID == b.MachineID && a.PID == b.PID && a.CreationToken != "" && a.CreationToken == b.CreationToken
}

func activeJob(record seam.JobRecord, owner seam.HostProcessIdentity) bool {
	if !sameIdentity(record.Owner, owner) || record.State == seam.JobTerminal {
		return false
	}
	return record.State == seam.JobAccepted || record.State == seam.JobStarting || record.State == seam.JobRunning
}

func (s *Store) Open(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobOutputCapture, error) {
	if !validTarget(target) {
		return nil, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	if s == nil || s.jobs == nil {
		return nil, outputErr(seam.CodeJobInvalid, "job repository is unavailable")
	}
	record, err := s.jobs.Get(ctx, target)
	if err != nil {
		return nil, err
	}
	if !activeJob(record, owner) {
		return nil, outputErr(seam.CodeJobDenied, "output owner is not active for this job")
	}
	ownerJSON, err := json.Marshal(owner)
	if err != nil {
		return nil, fmt.Errorf("joboutput: encode owner: %w", err)
	}
	tx, err := s.write(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRow(ctx, `SELECT 1 FROM command_job_output_captures WHERE job_id=? AND job_attempt_id=?`, target.JobID, target.JobAttemptID).Scan(&exists)
	if err == nil {
		return nil, outputErr(seam.CodeJobConflict, "output capture was already opened")
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("joboutput: inspect capture: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO command_job_output_captures(job_id,job_attempt_id,owner_json,updated_at) VALUES(?,?,?,?)`,
		target.JobID, target.JobAttemptID, string(ownerJSON), time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("joboutput: create capture: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("joboutput: commit capture: %w", err)
	}
	s.log.Info("job output capture opened", "receipt", true, "job_id", target.JobID, "job_attempt_id", target.JobAttemptID)
	return newCapture(s, target), nil
}

func (s *Store) Abandon(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	if !validTarget(target) {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	defer tx.Rollback()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if row.closed {
		return row.coverage(), nil
	}
	row.closed, row.unknownTail = true, true
	row.drainComplete = false
	row.addReason(lossUnknownTail)
	if err = updateCapture(ctx, tx, row); err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.JobOutputCoverage{}, fmt.Errorf("joboutput: commit abandon: %w", err)
	}
	return row.coverage(), nil
}
