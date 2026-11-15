package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	sequences := make(map[int64]seam.OpaqueID)
	ids := make(map[seam.OpaqueID]bool)
	var high int64
	stamp, err := s.homes.Jobs.ScanRetained(ctx, func(entry jobfiles.RetainedEntry) error {
		if entry.Problem != "" {
			return fmt.Errorf("retained jobs inventory is incomplete (%s)", entry.Problem)
		}
		if entry.Job.Kind != childJobKind {
			return nil
		}
		var rec childOriginRecord
		if json.Unmarshal(entry.Job.Body, &rec) != nil || string(rec.Admission.WorkOriginID) != entry.ID || rec.Admission.WorkOriginID == "" {
			return fmt.Errorf("retained child assignment %s has inconsistent identity", entry.ID)
		}
		for _, obs := range rec.Results {
			if err := ctx.Err(); err != nil {
				return err
			}
			// Ordering must remain available for legacy observations whose source
			// or publication evidence needs separate operator review.
			if obs.SchemaVersion != seam.ChildResultSchema || obs.ResultID == "" || obs.ReceiptID == "" || obs.ResultSequence < 1 || obs.ChildWorkOriginID != rec.Admission.WorkOriginID {
				return fmt.Errorf("retained child result identity or ordering is invalid")
			}
			if ids[obs.ResultID] || sequences[obs.ResultSequence] != "" {
				return fmt.Errorf("retained child result identity or sequence is duplicated")
			}
			ids[obs.ResultID], sequences[obs.ResultSequence] = true, obs.ResultID
			if obs.ResultSequence > high {
				high = obs.ResultSequence
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("read retained child result ordering: %w", err)
	}
	if s.homes.Jobs.RetainedStamp() != stamp {
		return fmt.Errorf("retained child results changed while initializing ordering; retry")
	}
	st.mu.Lock()
	if high > st.resultSeq {
		st.resultSeq = high
	}
	st.resultSeqReady = true
	st.mu.Unlock()
	return nil
}
