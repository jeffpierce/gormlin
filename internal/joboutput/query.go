package joboutput

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type captureRow struct {
	target         seam.JobTarget
	durableThrough int64
	retainedBytes  int64
	droppedBytes   int64
	reservedBytes  int64
	reservedChunks int64
	closed         bool
	drainComplete  bool
	unobservedTail bool
	lossReasons    []string
}

type segmentRow struct {
	start, end int64
	source     seam.JobOutputSource
	data       []byte
}

func rowFromCoverage(c seam.JobOutputCoverage) captureRow {
	return captureRow{
		target: c.JobTarget, durableThrough: c.DurableThrough, retainedBytes: c.RetainedBytes,
		droppedBytes: c.DroppedBytes, reservedBytes: c.ReservedBytes, reservedChunks: c.ReservedChunks,
		closed: c.Closed, drainComplete: c.DrainComplete, unobservedTail: c.UnobservedTail,
		lossReasons: append([]string{}, c.LossReasons...),
	}
}

// addReason records reason (at most eight are kept) and reports whether it is new.
func (r *captureRow) addReason(reason string) bool {
	for _, existing := range r.lossReasons {
		if existing == reason {
			return false
		}
	}
	if len(r.lossReasons) < 8 {
		r.lossReasons = append(r.lossReasons, reason)
	}
	return true
}

func (r captureRow) coverage() seam.JobOutputCoverage {
	lossReasons := make([]string, len(r.lossReasons))
	copy(lossReasons, r.lossReasons)
	return seam.JobOutputCoverage{
		JobTarget: r.target, DurableThrough: r.durableThrough, RetainedBytes: r.retainedBytes,
		DroppedBytes: r.droppedBytes, ReservedBytes: r.reservedBytes, ReservedChunks: r.reservedChunks,
		Closed: r.closed, DrainComplete: r.drainComplete, UnobservedTail: r.unobservedTail,
		LossReasons: lossReasons,
	}
}

func decodeLine(raw []byte, line *logLine) error {
	if err := json.Unmarshal(raw, line); err != nil {
		return outputErr(seam.CodeJobInvalid, "output log line is corrupt")
	}
	return nil
}

// inspect is the live capture's view while it runs, else the coverage in the
// job file. A capture that never closed has an unobserved tail.
func (s *Store) inspect(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	if c := s.liveCapture(target); c != nil {
		return c.coverage(), nil
	}
	record, err := s.jobs.Get(ctx, target)
	if err != nil {
		return seam.JobOutputCoverage{}, err
	}
	if record.Output == nil {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobMissing, "output capture was not found")
	}
	row := rowFromCoverage(*record.Output)
	if !row.closed {
		if _, err := s.fromLog(target, &row); err != nil {
			return seam.JobOutputCoverage{}, err
		}
		row.unobservedTail = true
		row.addReason(lossUnobservedTail)
	}
	return row.coverage(), nil
}

func (s *Store) Inspect(ctx context.Context, target seam.JobTarget) (seam.JobOutputCoverage, error) {
	if !validTarget(target) {
		return seam.JobOutputCoverage{}, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	return s.inspect(ctx, target)
}

var errPageFull = errors.New("page full")

// segments returns the retained lines that end after cursor, at most limit.
func (s *Store) segments(target seam.JobTarget, cursor int64, limit int) ([]segmentRow, error) {
	segments := make([]segmentRow, 0, limit)
	err := s.files.ReadJSONL(logPath(target), func(raw []byte) error {
		var line logLine
		if err := decodeLine(raw, &line); err != nil {
			return err
		}
		if line.End <= cursor {
			return nil
		}
		if int64(len(line.Data)) != line.End-line.Start {
			return outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		segments = append(segments, segmentRow{start: line.Start, end: line.End, source: line.Source, data: line.Data})
		if len(segments) >= limit {
			return errPageFull
		}
		return nil
	})
	if err != nil && !errors.Is(err, errPageFull) {
		return nil, fmt.Errorf("joboutput: read %s: %w", logPath(target), err)
	}
	return segments, nil
}

func (s *Store) Read(ctx context.Context, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	if !validTarget(query.JobTarget) || query.Cursor < 0 {
		return seam.JobOutputPage{}, outputErr(seam.CodeJobInvalid, "output query target or cursor is invalid")
	}
	maxBytes := query.MaxBytes
	if maxBytes <= 0 || maxBytes > seam.JobOutputQueryBytes {
		maxBytes = seam.JobOutputQueryBytes
	}
	coverage, err := s.inspect(ctx, query.JobTarget)
	if err != nil {
		coverage, err = s.pendingCoverage(ctx, query.JobTarget, err)
	}
	if err != nil {
		return seam.JobOutputPage{}, err
	}
	row := rowFromCoverage(coverage)
	segments, err := s.segments(query.JobTarget, query.Cursor, seam.JobOutputQueryParts+1)
	if err != nil {
		return seam.JobOutputPage{}, err
	}

	page := seam.JobOutputPage{Coverage: coverage, Parts: make([]seam.JobOutputPart, 0), RequestedCursor: query.Cursor, NextCursor: query.Cursor}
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
		start := segment.start
		if position > start {
			start = position
		}
		offset := int(start - segment.start)
		take := len(segment.data) - offset
		available := take
		if remaining := maxBytes - dataBytes; take > remaining {
			take = remaining
		}
		part := append([]byte(nil), segment.data[offset:offset+take]...)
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
	// UnobservedTail is a coverage gap, not a promise of another readable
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

// pendingCoverage answers a read in the gap between admission and the launch
// goroutine opening the capture: the job exists and has produced nothing, which
// is an empty open capture, not a missing one. Recovery still treats a job with
// no capture as never launched through Inspect, which stays strict.
func (s *Store) pendingCoverage(ctx context.Context, target seam.JobTarget, cause error) (seam.JobOutputCoverage, error) {
	var typed *Error
	if !errors.As(cause, &typed) || typed.Code != seam.CodeJobMissing {
		return seam.JobOutputCoverage{}, cause
	}
	record, err := s.jobs.Get(ctx, target)
	if err != nil || (record.State != seam.JobAccepted && record.State != seam.JobStarting) {
		return seam.JobOutputCoverage{}, cause
	}
	return seam.JobOutputCoverage{JobTarget: target, LossReasons: []string{}}, nil
}
