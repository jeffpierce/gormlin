package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// prepareChildResultSequence initializes allocation from both retained homes.
// The per-profile initialization mutex is independent of st.mu: no child
// projection lock is held over inventory I/O. A failed scan never enables
// allocation; startup and reads of unrelated children do not depend on it.
func (s *Store) prepareChildResultSequence(ctx context.Context, st *childState) error {
	st.resultSeqInitMu.Lock()
	defer st.resultSeqInitMu.Unlock()
	st.mu.Lock()
	ready := st.resultSeqReady
	st.mu.Unlock()
	if ready {
		return nil
	}
	// The high-water mark must come from one unchanged inventory, so a scan
	// that saw jobs change is repeated inside this call, a bounded number of
	// times, rather than failing the capture that asked for it.
	var err error
	for attempt := 0; attempt < childResultSequenceScans; attempt++ {
		var high int64
		if high, err = s.scanChildResultSequence(ctx); err == nil {
			st.mu.Lock()
			if high > st.resultSeq {
				st.resultSeq = high
			}
			st.resultSeqReady = true
			st.mu.Unlock()
			return nil
		}
		if !errors.Is(err, errChildResultsChanged) {
			return err
		}
	}
	return err
}

const childResultSequenceScans = 5

var errChildResultsChanged = errors.New("retained child results changed while initializing ordering; retry")

// scanChildResultSequence finds the highest result sequence retained in either
// home; a new result is numbered above it. Records are read as they are: a job
// file that cannot be read, or a child record or result an earlier version
// wrote in another shape (a duplicated or missing sequence), only cannot raise
// the mark. None of them is a reason to refuse a capture of any child.
func (s *Store) scanChildResultSequence(ctx context.Context) (int64, error) {
	var high int64
	stamp, err := s.homes.Jobs.ScanRetained(ctx, func(entry jobfiles.RetainedEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Problem != "" || entry.Job.Kind != childJobKind {
			return nil
		}
		var rec childOriginRecord
		if json.Unmarshal(entry.Job.Body, &rec) != nil {
			return nil
		}
		for _, obs := range rec.Results {
			high = max(high, obs.ResultSequence)
		}
		return nil
	})
	if errors.Is(err, jobfiles.ErrRetainedChanged) || (err == nil && s.homes.Jobs.RetainedStamp() != stamp) {
		return 0, errChildResultsChanged
	}
	if err != nil {
		return 0, fmt.Errorf("read retained child result ordering: %w", err)
	}
	return high, nil
}
