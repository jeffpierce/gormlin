package joboutput

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func updateCapture(ctx context.Context, tx *ledger.WriteTx, row captureRow) error {
	reasons, err := json.Marshal(row.lossReasons)
	if err != nil {
		return fmt.Errorf("joboutput: encode loss reasons: %w", err)
	}
	_, err = tx.Exec(ctx, `UPDATE command_job_output_captures SET durable_through=?,retained_bytes=?,dropped_bytes=?,reserved_bytes=?,reserved_chunks=?,closed=?,drain_complete=?,unknown_tail=?,loss_reasons_json=?,updated_at=? WHERE job_id=? AND job_attempt_id=?`,
		row.durableThrough, row.retainedBytes, row.droppedBytes, row.reservedBytes, row.reservedChunks,
		boolInt(row.closed), boolInt(row.drainComplete), boolInt(row.unknownTail), string(reasons), time.Now().UTC(), row.target.JobID, row.target.JobAttemptID)
	return err
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (s *Store) publishChunk(ctx context.Context, target seam.JobTarget, chunk outputChunk) error {
	publication, err := s.reserve(ctx, target, chunk)
	if err != nil {
		if code := errorCode(err); code == seam.CodeJobCapacity {
			reason := lossGlobalQuota
			if strings.Contains(err.Error(), "job output quota") {
				reason = lossJobQuota
			}
			return s.recordGap(ctx, target, chunk, reason)
		}
		return err
	}
	ref, err := s.objects.Put(context.Background(), chunk.data, "application/octet-stream")
	if err != nil {
		if markErr := s.failPublication(ctx, target, publication, chunk, lossPublication); markErr != nil {
			return markErr
		}
		return err
	}
	return s.commitPublication(ctx, target, publication, chunk, ref)
}

func errorCode(err error) seam.Code {
	var typed *Error
	if errors.As(err, &typed) {
		return typed.Code
	}
	return ""
}

func (s *Store) reserve(ctx context.Context, target seam.JobTarget, chunk outputChunk) (int64, error) {
	tx, err := s.write(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return 0, err
	}
	if row.closed {
		return 0, outputErr(seam.CodeJobConflict, "output capture is closed")
	}
	bytesCount := int64(len(chunk.data))
	if row.reservedBytes+bytesCount > seam.JobOutputPerJobBytes || row.reservedChunks+1 > seam.JobOutputPerJobChunks {
		return 0, outputErr(seam.CodeJobCapacity, "job output quota is full")
	}
	var globalBytes, globalChunks int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(reserved_bytes),0),COALESCE(SUM(reserved_chunks),0) FROM command_job_output_captures`).Scan(&globalBytes, &globalChunks); err != nil {
		return 0, fmt.Errorf("joboutput: read global quota: %w", err)
	}
	if globalBytes+bytesCount > seam.JobOutputTotalBytes || globalChunks+1 > seam.JobOutputTotalChunks {
		return 0, outputErr(seam.CodeJobCapacity, "global output quota is full")
	}
	publication := row.reservedChunks + 1
	row.reservedBytes += bytesCount
	row.reservedChunks++
	if err := updateCapture(ctx, tx, row); err != nil {
		return 0, fmt.Errorf("joboutput: reserve capture: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO command_job_output_publications(job_id,job_attempt_id,publication_no,start_offset,end_offset,source,state) VALUES(?,?,?,?,?,?,?)`,
		target.JobID, target.JobAttemptID, publication, chunk.start, chunk.start+bytesCount, chunk.source, "reserved"); err != nil {
		return 0, fmt.Errorf("joboutput: reserve publication: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("joboutput: commit reservation: %w", err)
	}
	return publication, nil
}

func (s *Store) recordGap(ctx context.Context, target seam.JobTarget, chunk outputChunk, reason string) error {
	tx, err := s.write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return err
	}
	if chunkEnd := chunk.start + int64(len(chunk.data)); chunkEnd > row.durableThrough {
		row.durableThrough = chunkEnd
	}
	row.droppedBytes += int64(len(chunk.data))
	row.addReason(reason)
	if err := updateCapture(ctx, tx, row); err != nil {
		return fmt.Errorf("joboutput: persist gap: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("joboutput: commit gap: %w", err)
	}
	return nil
}

func (s *Store) failPublication(ctx context.Context, target seam.JobTarget, publication int64, chunk outputChunk, reason string) error {
	tx, err := s.write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return err
	}
	if chunkEnd := chunk.start + int64(len(chunk.data)); chunkEnd > row.durableThrough {
		row.durableThrough = chunkEnd
	}
	row.droppedBytes += int64(len(chunk.data))
	row.addReason(reason)
	if _, err = tx.Exec(ctx, `UPDATE command_job_output_publications SET state='failed',error_code=? WHERE job_id=? AND job_attempt_id=? AND publication_no=?`, reason, target.JobID, target.JobAttemptID, publication); err != nil {
		return fmt.Errorf("joboutput: mark publication failed: %w", err)
	}
	if err = updateCapture(ctx, tx, row); err != nil {
		return fmt.Errorf("joboutput: persist failed publication: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("joboutput: commit failed publication: %w", err)
	}
	return nil
}

func (s *Store) commitPublication(ctx context.Context, target seam.JobTarget, publication int64, chunk outputChunk, ref objects.Ref) error {
	tx, err := s.write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return err
	}
	chunkEnd := chunk.start + int64(len(chunk.data))
	if chunkEnd > row.durableThrough {
		row.durableThrough = chunkEnd
	}
	row.retainedBytes += int64(len(chunk.data))
	if _, err = tx.Exec(ctx, `INSERT INTO command_job_output_segments(job_id,job_attempt_id,start_offset,end_offset,source,object_digest,object_media_type,object_size,publication_no) VALUES(?,?,?,?,?,?,?,?,?)`,
		target.JobID, target.JobAttemptID, chunk.start, chunkEnd, chunk.source, ref.Digest, ref.MediaType, ref.Size, publication); err != nil {
		return fmt.Errorf("joboutput: persist segment: %w", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE command_job_output_publications SET state='published',object_digest=?,object_media_type=?,object_size=? WHERE job_id=? AND job_attempt_id=? AND publication_no=?`,
		ref.Digest, ref.MediaType, ref.Size, target.JobID, target.JobAttemptID, publication); err != nil {
		return fmt.Errorf("joboutput: publish reference: %w", err)
	}
	if err = updateCapture(ctx, tx, row); err != nil {
		return fmt.Errorf("joboutput: persist coverage: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("joboutput: commit segment: %w", err)
	}
	return nil
}

func (s *Store) finishCapture(ctx context.Context, target seam.JobTarget, drainComplete bool, observed, dropped int64, reasons map[string]bool, persistenceFailed bool) (seam.JobOutputCoverage, error) {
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
	if !persistenceFailed && observed > row.durableThrough {
		row.durableThrough = observed
	}
	row.droppedBytes += dropped
	for reason := range reasons {
		row.addReason(reason)
	}
	row.closed, row.drainComplete = true, drainComplete
	row.unknownTail = row.unknownTail || !drainComplete || persistenceFailed
	if persistenceFailed {
		row.addReason(lossPublication)
	}
	if row.unknownTail {
		row.addReason(lossUnknownTail)
	}
	if err := updateCapture(ctx, tx, row); err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if err := tx.Commit(); err != nil {
		return seam.JobOutputCoverage{}, fmt.Errorf("joboutput: commit final coverage: %w", err)
	}
	return row.coverage(), nil
}
