package jobs

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobResultOutbox = (*Store)(nil)

func readOutboxRow(row interface{ Scan(...any) error }) (seam.JobResultOutboxRecord, error) {
	var resultID, resultRaw, state, reason, publication, created, updated string
	var revision int64
	if err := row.Scan(&resultID, &revision, &resultRaw, &state, &reason, &publication, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobMissing, "job result was not found")
		}
		return seam.JobResultOutboxRecord{}, safeDBError("read job result", err)
	}
	var result seam.JobTerminalResult
	if err := decode(resultRaw, &result); err != nil {
		return seam.JobResultOutboxRecord{}, safeDBError("decode job result", err)
	}
	record := seam.JobResultOutboxRecord{ResultID: seam.OpaqueID(resultID), Revision: revision, Result: result, State: seam.JobResultDeliveryState(state), ReasonCode: reason}
	var err error
	if created != "" {
		record.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return seam.JobResultOutboxRecord{}, safeDBError("parse job result creation time", err)
		}
	}
	if updated != "" {
		record.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
		if err != nil {
			return seam.JobResultOutboxRecord{}, safeDBError("parse job result update time", err)
		}
	}
	if publication != "" {
		var pub seam.JobResultPublication
		if err = decode(publication, &pub); err != nil {
			return seam.JobResultOutboxRecord{}, safeDBError("decode job result publication", err)
		}
		record.Publication = &pub
	}
	return record, nil
}

const outboxColumns = `result_id,revision,result_json,state,reason_code,publication_json,created_at,updated_at`

func readOutboxTx(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	return readOutboxRow(tx.QueryRow(ctx, `SELECT `+outboxColumns+` FROM command_job_result_outbox WHERE result_id=?`, resultID))
}

// ReadJobResultTx requalifies the outbox evidence against the retained job
// and waiter while the caller's publication writer is still open. Returning
// the producer from that same read prevents a conversation publisher from
// selecting a different source capability after the result was settled.
func (s *Store) ReadJobResultTx(ctx context.Context, tx *ledger.WriteTx, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, seam.JobProducer, error) {
	if resultID == "" || tx == nil || s == nil || !tx.BelongsTo(s.ledger) {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, jobErr(seam.CodeJobInvalid, "job result transaction or identity is invalid")
	}
	record, err := readOutboxTx(ctx, tx, resultID)
	if err != nil {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, err
	}
	job, err := loadJob(ctx, tx, record.Result.Source)
	if err != nil {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, err
	}
	if job.State != seam.JobTerminal || record.Result.Source != job.JobTarget ||
		record.Result.SourceReceiptID == "" || record.Result.SourceReceiptID != job.ReceiptID ||
		record.Result.WaiterID == "" || !validOutcome(record.Result.Outcome) || record.Result.Outcome != job.Outcome {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, jobErr(seam.CodeJobConflict, "job result no longer matches retained terminal job")
	}
	waiter, err := loadWaiterForJob(ctx, tx, job.JobTarget, record.Result.WaiterID)
	if err != nil {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, err
	}
	if waiter.State != seam.JobWaiterTerminal || waiter.TransferCommandID == "" ||
		waiter.TransferReceiptID == "" || !sameJSON(record.Result.Parent, waiter.Parent) {
		return seam.JobResultOutboxRecord{}, seam.JobProducer{}, jobErr(seam.CodeJobConflict, "job result waiter evidence changed")
	}
	return record, job.Producer, nil
}

func (s *Store) ReadJobResult(ctx context.Context, resultID seam.OpaqueID) (seam.JobResultOutboxRecord, error) {
	if resultID == "" {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result identity is invalid")
	}
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobResultOutboxRecord{}, safeDBError("begin job result read", err)
	}
	defer tx.Close()
	return readOutboxTx(ctx, tx, resultID)
}

func (s *Store) PendingJobResults(ctx context.Context, limit int) ([]seam.JobResultOutboxRecord, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return nil, jobErr(seam.CodeJobInvalid, "job result limit is outside the bounded range")
	}
	tx, err := s.read(ctx)
	if err != nil {
		return nil, safeDBError("begin pending job result read", err)
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT `+outboxColumns+` FROM command_job_result_outbox WHERE state IN (?,?) ORDER BY updated_at ASC, result_id ASC LIMIT ?`, seam.JobResultPending, seam.JobResultHeld, limit)
	if err != nil {
		return nil, safeDBError("read pending job results", err)
	}
	defer rows.Close()
	results := make([]seam.JobResultOutboxRecord, 0, limit)
	for rows.Next() {
		record, scanErr := readOutboxRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		results = append(results, record)
	}
	if err = rows.Err(); err != nil {
		return nil, safeDBError("read pending job result rows", err)
	}
	return results, nil
}

func (s *Store) RecordJobResultDelivery(ctx context.Context, resultID seam.OpaqueID, expectedRevision int64, delivery seam.JobResultDelivery) (seam.JobResultOutboxRecord, error) {
	if resultID == "" || expectedRevision < 1 || (delivery.State != seam.JobResultHeld && delivery.State != seam.JobResultEnrolled) || (delivery.State == seam.JobResultEnrolled && delivery.Publication == nil) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery or revision is invalid")
	}
	if len(delivery.ReasonCode) > 256 || !utf8.ValidString(delivery.ReasonCode) || strings.ContainsAny(delivery.ReasonCode, "\r\n") {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobInvalid, "job result delivery reason is outside the bounded form")
	}
	if delivery.Publication != nil && delivery.Publication.ResultID != resultID {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication identity does not match result")
	}
	if delivery.Publication != nil && delivery.State != seam.JobResultEnrolled {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication requires wake enrollment")
	}
	if delivery.State == seam.JobResultEnrolled && !completePublication(delivery.Publication) {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result wake publication is incomplete")
	}
	tx, err := s.write(ctx)
	if err != nil {
		return seam.JobResultOutboxRecord{}, safeDBError("begin job result delivery", err)
	}
	defer tx.Rollback()
	record, err := readOutboxTx(ctx, tx, resultID)
	if err != nil {
		return seam.JobResultOutboxRecord{}, err
	}
	if record.Revision != expectedRevision {
		if record.State == delivery.State && record.ReasonCode == delivery.ReasonCode && sameJSON(record.Publication, delivery.Publication) {
			_ = tx.Rollback()
			return record, nil
		}
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobStale, "job result delivery revision is stale")
	}
	if record.State == seam.JobResultEnrolled && delivery.State != seam.JobResultEnrolled {
		return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "enrolled job result cannot return to held")
	}
	if record.Publication != nil {
		if delivery.Publication == nil || !sameJSON(record.Publication, delivery.Publication) {
			return seam.JobResultOutboxRecord{}, jobErr(seam.CodeJobConflict, "job result publication is immutable")
		}
	}
	publicationRaw := ""
	if delivery.Publication != nil {
		publicationRaw, err = encode(*delivery.Publication)
		if err != nil {
			return seam.JobResultOutboxRecord{}, safeDBError("encode job result publication", err)
		}
	}
	updated := now()
	if _, err = tx.Exec(ctx, `UPDATE command_job_result_outbox SET revision=?,state=?,reason_code=?,publication_json=?,updated_at=? WHERE result_id=? AND revision=?`, record.Revision+1, delivery.State, delivery.ReasonCode, publicationRaw, updated.UTC().Format(time.RFC3339Nano), resultID, expectedRevision); err != nil {
		return seam.JobResultOutboxRecord{}, safeDBError("persist job result delivery", err)
	}
	if err = tx.Commit(); err != nil {
		return seam.JobResultOutboxRecord{}, safeDBError("commit job result delivery", err)
	}
	record.Revision++
	record.State, record.ReasonCode, record.Publication, record.UpdatedAt = delivery.State, delivery.ReasonCode, delivery.Publication, updated
	return record, nil
}

func completePublication(publication *seam.JobResultPublication) bool {
	if publication == nil || publication.ResultID == "" || publication.ReceiptID == "" {
		return false
	}
	wake := publication.Wake
	return wake.SchemaVersion == seam.WakeAdmissionSchema && wake.WorkOriginID != "" &&
		wake.CommandID != "" && wake.OperationID != "" && wake.TraceID != "" &&
		wake.ReceiptID != "" && wake.ProducerRevision > 0 && wake.WakeSequence > 0 &&
		wake.Frame.FrameID != ""
}

func readOutboxByWaiter(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, waiter seam.JobWaiter) (*seam.JobResultOutboxRecord, error) {
	var resultID seam.OpaqueID
	if err := tx.QueryRow(ctx, `SELECT result_id FROM command_job_result_outbox WHERE job_id=? AND job_attempt_id=? AND waiter_id=?`, waiter.JobID, waiter.JobAttemptID, waiter.WaiterID).Scan(&resultID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, safeDBError("read waiter result link", err)
	}
	record, err := readOutboxTx(ctx, tx, resultID)
	if err != nil {
		return nil, err
	}
	return &record, nil
}
