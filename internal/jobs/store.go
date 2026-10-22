package jobs

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Store is the durable command-job lifecycle authority. It contains no
// process handles and never performs an OS operation.
type Store struct {
	ledger *ledger.Ledger
	log    *slog.Logger
}

var _ seam.JobRepository = (*Store)(nil)

func NewStore(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log.With("module", "jobs")}
}

func (s *Store) write(ctx context.Context) (*ledger.WriteTx, error) {
	if s == nil || s.ledger == nil {
		return nil, jobErr(seam.CodeJobInvalid, "job ledger is unavailable")
	}
	return s.ledger.BeginWrite(ctx)
}

func (s *Store) read(ctx context.Context) (*ledger.ReadTx, error) {
	if s == nil || s.ledger == nil {
		return nil, jobErr(seam.CodeJobInvalid, "job ledger is unavailable")
	}
	return s.ledger.BeginRead(ctx)
}

func scanJob(row interface{ Scan(...any) error }) (seam.JobRecord, error) {
	var (
		jobID, attemptID, principal, host, digest, producerJSON, recordJSON string
		state, outcome, created, updated                                    string
		control                                                             int64
	)
	if err := row.Scan(&jobID, &attemptID, &principal, &host, &digest, &producerJSON, &recordJSON,
		&state, &outcome, &control, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seam.JobRecord{}, jobErr(seam.CodeJobMissing, "job target was not found")
		}
		return seam.JobRecord{}, safeDBError("read job", err)
	}
	var record seam.JobRecord
	if err := decode(recordJSON, &record); err != nil {
		return seam.JobRecord{}, safeDBError("decode job record", err)
	}
	// These columns are the query/index authority; repair only fields that the
	// JSON projection could not have represented, never the command body.
	record.JobID, record.JobAttemptID = seam.OpaqueID(jobID), seam.OpaqueID(attemptID)
	record.Producer.PrincipalID, record.Producer.HostID = seam.OpaqueID(principal), seam.OpaqueID(host)
	record.RequestDigest = digest
	record.State, record.Outcome = seam.JobState(state), seam.JobOutcome(outcome)
	record.ControlRevision = control
	return record, nil
}

func loadJob(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, target seam.JobTarget) (seam.JobRecord, error) {
	return scanJob(tx.QueryRow(ctx, `SELECT job_id,job_attempt_id,principal_id,host_id,request_digest,producer_json,record_json,state,outcome,control_revision,created_at,updated_at FROM command_jobs WHERE job_id=? AND job_attempt_id=?`, target.JobID, target.JobAttemptID))
}

func putJob(ctx context.Context, tx *ledger.WriteTx, record seam.JobRecord) error {
	raw, err := encode(record)
	if err != nil {
		return safeDBError("encode job record", err)
	}
	producer, err := encode(record.Producer)
	if err != nil {
		return safeDBError("encode job producer", err)
	}
	_, err = tx.Exec(ctx, `UPDATE command_jobs SET principal_id=?,host_id=?,request_digest=?,producer_json=?,record_json=?,state=?,outcome=?,control_revision=?,updated_at=? WHERE job_id=? AND job_attempt_id=?`,
		record.Producer.PrincipalID, record.Producer.HostID, record.RequestDigest, producer, raw,
		record.State, record.Outcome, record.ControlRevision, record.UpdatedAt.UTC().Format(time.RFC3339Nano), record.JobID, record.JobAttemptID)
	return safeDBError("update job", err)
}

func (s *Store) logState(record seam.JobRecord, event string) {
	s.log.Info("job lifecycle receipt", "receipt", true, "event", event,
		"job_id", record.JobID, "job_attempt_id", record.JobAttemptID,
		"principal_id", record.Producer.PrincipalID, "host_id", record.Producer.HostID,
		"state", record.State, "outcome", record.Outcome,
		"control_revision", record.ControlRevision)
}
