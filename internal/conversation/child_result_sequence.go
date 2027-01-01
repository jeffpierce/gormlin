package conversation

import (
	"context"
	"encoding/json"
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
	// Other jobs being written while the scan runs does not change the answer: this
	// process allocates no result sequence until the scan has finished, and it is the
	// only writer of child results, so one pass sees the highest mark.
	high, err := s.scanChildResultSequence(ctx)
	if err != nil {
		return err
	}
	st.mu.Lock()
	if high > st.resultSeq {
		st.resultSeq = high
	}
	st.resultSeqReady = true
	st.mu.Unlock()
	return nil
}

// scanChildResultSequence finds the highest result sequence retained in either
// home; a new result is numbered above it. Records are read as they are: a job
// file that cannot be read, or a child record or result an earlier version
// wrote in another shape (a duplicated or missing sequence), only cannot raise
// the mark. None of them is a reason to refuse a capture of any child.
func (s *Store) scanChildResultSequence(ctx context.Context) (int64, error) {
	var high int64
	_, _, err := s.homes.Jobs.ScanRetainedKind(ctx, childJobKind, func(entry jobfiles.RetainedEntry) error { // the child folders only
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
	if err != nil {
		return 0, fmt.Errorf("read retained child result ordering: %w", err)
	}
	return high, nil
}
