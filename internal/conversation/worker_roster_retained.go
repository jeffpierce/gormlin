package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// workerRosterOrigins validates the whole retained inventory before allowing a
// page to be published. Exact pending captures may use their loaded immutable
// admission as an unavailable row; all unrelated damaged evidence is fatal.
func (s *Store) workerRosterOrigins(ctx context.Context) ([]childOriginRecord, jobfiles.RetainedStamp, map[seam.OpaqueID]bool, error) {
	var zero jobfiles.RetainedStamp
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return nil, zero, nil, fmt.Errorf("worker assignment storage is unavailable")
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return nil, zero, nil, err
	}
	origins, err := s.childOriginList()
	if err != nil {
		return nil, zero, nil, err
	}
	known := make(map[seam.OpaqueID]childOriginRecord, len(origins))
	for _, rec := range origins {
		known[rec.Admission.WorkOriginID] = rec
	}
	active := make(map[seam.OpaqueID]seam.ChildAdmission, len(origins))
	pending := make(map[seam.OpaqueID]bool)
	stamp, err := s.homes.Jobs.ScanRetained(ctx, func(entry jobfiles.RetainedEntry) error {
		id := seam.OpaqueID(entry.ID)
		rec, knownOrigin := known[id]
		isPending := knownOrigin && checkPendingChildCaptureOrigin(root, id) != nil
		if entry.Problem != "" {
			if entry.Problem == jobfiles.RetainedUnreadable && isPending {
				pending[id] = true
				active[id] = rec.Admission
				return nil
			}
			return fmt.Errorf("retained jobs inventory is incomplete (%s)", entry.Problem)
		}
		if isPending && entry.Job.Kind != childJobKind {
			return fmt.Errorf("pending worker assignment %s has a conflicting retained kind", entry.ID)
		}
		if isPending {
			pending[id] = true
			active[id] = rec.Admission
			return nil
		}
		if entry.Archived || entry.Job.Kind != childJobKind {
			return nil
		}
		var retained childOriginRecord
		if json.Unmarshal(entry.Job.Body, &retained) != nil || retained.Admission.WorkOriginID == "" || string(retained.Admission.WorkOriginID) != entry.ID {
			return fmt.Errorf("worker assignment %s is unreadable or has a conflicting origin", entry.ID)
		}
		active[retained.Admission.WorkOriginID] = retained.Admission
		return nil
	})
	if err != nil {
		return nil, zero, nil, fmt.Errorf("read retained worker assignments: %w", err)
	}
	for _, rec := range origins {
		if err = ctx.Err(); err != nil {
			return nil, zero, nil, err
		}
		id := rec.Admission.WorkOriginID
		if checkPendingChildCaptureOrigin(root, id) != nil {
			pending[id] = true
			active[id] = rec.Admission
		}
	}
	if len(active) != len(origins) {
		return nil, zero, nil, fmt.Errorf("worker assignments are changing or some retained assignments could not be loaded; refresh the worker list")
	}
	for _, rec := range origins {
		retained, ok := active[rec.Admission.WorkOriginID]
		if !ok || !reflect.DeepEqual(retained, rec.Admission) {
			return nil, zero, nil, fmt.Errorf("a worker assignment changed while the roster was read; refresh the worker list")
		}
	}
	return origins, stamp, pending, nil
}
