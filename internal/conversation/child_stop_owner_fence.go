package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type childStopAssignment struct {
	admission      seam.ChildAdmission
	state          string
	boot, archived bool
}

// readChildStopAssignment qualifies one retained assignment against this
// Store's projection, when present. Cold control does not adopt result bodies.
func (s *Store) readChildStopAssignment(st *childState, origin seam.OpaqueID) (childStopAssignment, error) {
	var out childStopAssignment
	if err := checkPendingChildCaptureOrigin(st.root, origin); err != nil {
		return out, err
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil {
		return out, fmt.Errorf("read retained child assignment for Stop: %w", err)
	}
	var retained childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil || retained.Admission.WorkOriginID != origin || retained.Admission.ProducerRevision <= 0 {
		return out, admissionConflict("child_stop_assignment_unavailable", "The retained child assignment is unreadable or has a different identity.")
	}
	st.mu.Lock()
	projected, found := st.origins[origin]
	full := found
	_, boot := st.bootOrigins[origin]
	loaded := st.loaded
	if !found {
		projected, found = st.light[origin]
		boot = found
	}
	if archived {
		projected, found = st.recoveredOrigins[origin]
		full = found
	}
	st.mu.Unlock()
	if err := checkPendingChildCaptureOrigin(st.root, origin); err != nil {
		return out, err
	}
	if (found && (!reflect.DeepEqual(projected.Admission, retained.Admission) || (full && !sameChildCommand(projected, retained)))) || (!archived && loaded && !found) {
		return out, admissionConflict("child_stop_assignment_changed", "The retained child assignment differs from its loaded owner. Refresh and retry.")
	}
	return childStopAssignment{admission: retained.Admission, state: job.State, boot: boot || !found, archived: archived}, nil
}

// beginChildStopOperation holds placement stable for a retained Stop. Live
// cancellation uses the invocation's process-local owner instead.
func (s *Store) beginChildStopOperation(ctx context.Context, st *childState, origin seam.OpaqueID) (func(), error) {
	finishControl, err := beginPendingSensitiveChildControl(st.root, origin)
	if err != nil {
		return nil, err
	}
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(origin))
	if err != nil {
		finishControl()
		return nil, err
	}
	return func() { defer finishControl(); finish() }, nil
}
