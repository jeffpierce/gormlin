package conversation

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ListWorkExecutions(ctx context.Context, after int64, limit int) (seam.WorkExecutionPage, error) {
	var out seam.WorkExecutionPage
	if after < 0 || limit < 0 || limit > 100 {
		return out, admissionProtocol("execution_page_bounds", "Execution page bounds are invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	work.mu.Lock()
	var entries []seam.WorkExecutionEnrollment
	for _, id := range work.enrollOrder {
		entry := work.enrollments[id]
		if _, gone := work.abandoned[id]; gone {
			continue // abandoned: terminal for enrollment, no longer swept
		}
		if entry.enrollment.Sequence > after {
			entries = append(entries, entry.enrollment)
		}
		if len(entries) > limit {
			break
		}
	}
	work.mu.Unlock()
	out.HasMore = len(entries) > limit
	if out.HasMore {
		entries = entries[:limit]
	}
	out.Entries = entries
	out.ThroughSequence = after
	if len(out.Entries) > 0 {
		out.ThroughSequence = out.Entries[len(out.Entries)-1].Sequence
	}
	raw, _ := json.Marshal(out)
	if len(raw) > 16<<20 {
		return seam.WorkExecutionPage{}, admissionProtocol("execution_page_bounds", "The execution page exceeds its bound.")
	}
	return out, nil
}
