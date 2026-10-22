package joboutput

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const captureSelect = `SELECT job_id,job_attempt_id,durable_through,retained_bytes,dropped_bytes,reserved_bytes,reserved_chunks,closed,drain_complete,unknown_tail,loss_reasons_json FROM command_job_output_captures WHERE job_id=? AND job_attempt_id=?`

type captureRow struct {
	target         seam.JobTarget
	durableThrough int64
	retainedBytes  int64
	droppedBytes   int64
	reservedBytes  int64
	reservedChunks int64
	closed         bool
	drainComplete  bool
	unknownTail    bool
	lossReasons    []string
}

type segmentRow struct {
	start, end int64
	source     seam.JobOutputSource
	ref        objects.Ref
}

func scanCapture(row interface{ Scan(...any) error }) (captureRow, error) {
	var out captureRow
	var jobID, attemptID, reasons string
	var closed, drain, unknown int
	if err := row.Scan(&jobID, &attemptID, &out.durableThrough, &out.retainedBytes, &out.droppedBytes,
		&out.reservedBytes, &out.reservedChunks, &closed, &drain, &unknown, &reasons); err != nil {
		if err == sql.ErrNoRows {
			return captureRow{}, outputErr(seam.CodeJobMissing, "output capture was not found")
		}
		return captureRow{}, fmt.Errorf("joboutput: read capture: %w", err)
	}
	out.target = seam.JobTarget{JobID: seam.OpaqueID(jobID), JobAttemptID: seam.OpaqueID(attemptID)}
	out.closed, out.drainComplete, out.unknownTail = closed != 0, drain != 0, unknown != 0
	if err := json.Unmarshal([]byte(reasons), &out.lossReasons); err != nil {
		return captureRow{}, fmt.Errorf("joboutput: decode loss reasons: %w", err)
	}
	return out, nil
}

func (r *captureRow) addReason(reason string) {
	for _, existing := range r.lossReasons {
		if existing == reason {
			return
		}
	}
	if len(r.lossReasons) < 8 {
		r.lossReasons = append(r.lossReasons, reason)
	}
}

func (r captureRow) coverage() seam.JobOutputCoverage {
	lossReasons := make([]string, len(r.lossReasons))
	copy(lossReasons, r.lossReasons)
	return seam.JobOutputCoverage{
		JobTarget: r.target, DurableThrough: r.durableThrough, RetainedBytes: r.retainedBytes,
		DroppedBytes: r.droppedBytes, ReservedBytes: r.reservedBytes, ReservedChunks: r.reservedChunks,
		Closed: r.closed, DrainComplete: r.drainComplete, UnknownTail: r.unknownTail,
		LossReasons: lossReasons,
	}
}

func (s *Store) inspect(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	defer tx.Close()
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, target.JobID, target.JobAttemptID))
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if !row.closed {
		row.unknownTail = true
		row.addReason(lossUnknownTail)
	}
	return row.coverage(), nil
}

func (s *Store) Inspect(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	if !validTarget(target) {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	return s.inspect(ctx, target)
}

func (s *Store) Read(ctx context.Context, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	if !validTarget(query.JobTarget) || query.Cursor < 0 {
		return seam.JobOutputPage{}, outputErr(seam.CodeJobInvalid, "output query target or cursor is invalid")
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 || maxBytes > seam.JobOutputQueryBytes {
		maxBytes = seam.JobOutputQueryBytes
	}
	tx, err := s.read(ctx)
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	row, err := scanCapture(tx.QueryRow(ctx, captureSelect, query.JobID, query.JobAttemptID))
	if err != nil {
		_ = tx.Close()
		return seam.JobOutputPage{}, err
	}
	if !row.closed {
		row.unknownTail = true
		row.addReason(lossUnknownTail)
	}
	rows, err := tx.Query(ctx, `SELECT start_offset,end_offset,source,object_digest,object_media_type,object_size FROM command_job_output_segments WHERE job_id=? AND job_attempt_id=? AND end_offset>? ORDER BY start_offset LIMIT ?`,
		query.JobID, query.JobAttemptID, query.Cursor, seam.JobOutputQueryParts+1)
	if err != nil {
		_ = tx.Close()
		return seam.JobOutputPage{}, fmt.Errorf("joboutput: query segments: %w", err)
	}
	segments := make([]segmentRow, 0, seam.JobOutputQueryParts+1)
	for rows.Next() {
		var segment segmentRow
		if err := rows.Scan(&segment.start, &segment.end, &segment.source, &segment.ref.Digest, &segment.ref.MediaType, &segment.ref.Size); err != nil {
			rows.Close()
			_ = tx.Close()
			return seam.JobOutputPage{}, fmt.Errorf("joboutput: scan segment: %w", err)
		}
		segments = append(segments, segment)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		_ = tx.Close()
		return seam.JobOutputPage{}, fmt.Errorf("joboutput: read segments: %w", err)
	}
	rows.Close()
	if err := tx.Close(); err != nil {
		return seam.JobOutputPage{}, fmt.Errorf("joboutput: close segment read: %w", err)
	}

	page := seam.JobOutputPage{Coverage: row.coverage(), Parts: make([]seam.JobOutputPart, 0), RequestedCursor: query.Cursor, NextCursor: query.Cursor}
	position, dataBytes := query.Cursor, 0
	stoppedBeforeEnd := false
	for _, segment := range segments {
		if len(page.Parts) >= seam.JobOutputQueryParts {
			stoppedBeforeEnd = true
			break
		}
		if segment.start > position {
			end := segment.start
			if end > row.durableThrough {
				end = row.durableThrough
			}
			if end > position {
				page.Parts = append(page.Parts, seam.JobOutputPart{Start: position, End: end, Gap: true, GapReason: gapReason(row)})
				position = end
			}
		}
		// A gap is a part too. If it used the final slot, leave this retained
		// segment at the next cursor instead of adding a 129th part or hiding it.
		if position >= row.durableThrough || dataBytes >= maxBytes || len(page.Parts) >= seam.JobOutputQueryParts {
			stoppedBeforeEnd = true
			break
		}
		if segment.end <= position {
			continue
		}
		data, err := s.objects.Read(ctx, segment.ref)
		if err != nil {
			return seam.JobOutputPage{}, fmt.Errorf("joboutput: read output object: %w", err)
		}
		start := segment.start
		if position > start {
			start = position
		}
		offset := int(start - segment.start)
		available := len(data) - offset
		if available < 0 || int64(available) != segment.end-start {
			return seam.JobOutputPage{}, outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		take := available
		if remaining := maxBytes - dataBytes; take > remaining {
			take = remaining
		}
		part := append([]byte(nil), data[offset:offset+take]...)
		page.Parts = append(page.Parts, seam.JobOutputPart{Start: start, End: start + int64(take), Source: segment.source, Data: part})
		position, dataBytes = start+int64(take), dataBytes+take
		if take < available {
			stoppedBeforeEnd = true
			break
		}
	}
	if !stoppedBeforeEnd && position < row.durableThrough && len(page.Parts) < seam.JobOutputQueryParts {
		page.Parts = append(page.Parts, seam.JobOutputPart{Start: position, End: row.durableThrough, Gap: true, GapReason: gapReason(row)})
		position = row.durableThrough
	}
	page.NextCursor = position
	// UnknownTail is coverage uncertainty, not a promise of another readable
	// committed page. Consumers can refresh a live job independently of paging.
	page.HasMore = page.NextCursor < row.durableThrough
	return page, nil
}

func gapReason(row captureRow) string {
	if len(row.lossReasons) > 0 {
		return row.lossReasons[0]
	}
	return "not_retained"
}
