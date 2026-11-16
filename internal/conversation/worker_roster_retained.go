package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workerRosterOrigins lists the worker assignments this process holds and
// refuses the page only for damaged retained evidence. Exact pending captures
// may use their loaded immutable admission as an unavailable row; all
// unrelated damaged evidence is fatal. Assignments being written while the
// list is read (agents at work) are not damage: the roster shows what the
// process holds, and a change during the read is shown by the next read.
func (s *Store) workerRosterOrigins(ctx context.Context) ([]childOriginRecord, error) {
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return nil, fmt.Errorf("worker assignment storage is unavailable")
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return nil, err
	}
	origins, err := s.childOriginList()
	if err != nil {
		return nil, err
	}
	known := make(map[seam.OpaqueID]bool, len(origins))
	for _, rec := range origins {
		known[rec.Admission.WorkOriginID] = true
	}
	_, err = s.homes.Jobs.ScanRetained(ctx, func(entry jobfiles.RetainedEntry) error {
		id := seam.OpaqueID(entry.ID)
		isPending := known[id] && checkPendingChildCaptureOrigin(root, id) != nil
		if entry.Problem != "" {
			if entry.Problem == jobfiles.RetainedUnreadable && isPending {
				return nil
			}
			return fmt.Errorf("retained jobs inventory is incomplete (%s)", entry.Problem)
		}
		if isPending && entry.Job.Kind != childJobKind {
			return fmt.Errorf("pending worker assignment %s has a conflicting retained kind", entry.ID)
		}
		if isPending {
			return nil
		}
		if entry.Archived || entry.Job.Kind != childJobKind {
			return nil
		}
		var retained childOriginRecord
		if json.Unmarshal(entry.Job.Body, &retained) != nil || retained.Admission.WorkOriginID == "" || string(retained.Admission.WorkOriginID) != entry.ID {
			return fmt.Errorf("worker assignment %s is unreadable or has a conflicting origin", entry.ID)
		}
		return nil
	})
	if err != nil && !errors.Is(err, jobfiles.ErrRetainedChanged) {
		return nil, fmt.Errorf("read retained worker assignments: %w", err)
	}
	return origins, ctx.Err()
}
