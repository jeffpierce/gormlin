package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginChildStopOperation holds the exact assignment stable through the Stop
// decision and settlement. Archive can win before this registration, but may
// not move the job while a registered Stop is using its active projection.
func (s *Store) beginChildStopOperation(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (func(), error) {
	if p == nil {
		return nil, producerUnavailable("producer_capability_invalid")
	}
	if err := p.validFor(s); err != nil {
		return nil, err
	}
	if s == nil || s.homes == nil || s.homes.Jobs == nil {
		return nil, producerUnavailable("child_assignment_unavailable")
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return nil, err
	}
	finishControl, err := beginPendingSensitiveChildControl(root, origin)
	if err != nil {
		return nil, err
	}
	registered := false
	var finish func()
	defer func() {
		if !registered {
			defer finishControl()
			if finish != nil {
				finish()
			}
		}
	}()
	finish, err = s.homes.Jobs.BeginOwnerOperation(ctx, string(origin))
	if err != nil {
		return nil, err
	}
	if err = s.validateChildStopAssignment(p, origin); err != nil {
		return nil, err
	}
	registered = true
	return func() { defer finishControl(); finish() }, nil
}

func (s *Store) validateChildStopAssignment(p *WorkProducer, origin seam.OpaqueID) error {
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return err
	}
	if err = checkPendingChildCaptureOrigin(root, origin); err != nil {
		return err
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil {
		return fmt.Errorf("read retained child assignment for Stop: %w", err)
	}
	var retained childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil || retained.Admission.WorkOriginID != origin {
		return admissionConflict("child_stop_assignment_unavailable", "The retained child assignment is unreadable or has a different identity.")
	}
	if retained.Admission.Producer != p.identity {
		return admissionProtocol("child_result_producer_mismatch", "The child assignment belongs to a different work producer.")
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	st.mu.Lock()
	projected, found := st.origins[origin]
	recovered, recoveredFound := st.recoveredOrigins[origin]
	stop, stopped := st.stops[origin]
	st.mu.Unlock()
	if err = checkPendingChildCaptureOrigin(root, origin); err != nil {
		return err
	}
	if archived {
		// Preserve the existing exact archived Stop replay; a new Stop needs
		// the active assignment and must not mutate an archived projection.
		if !recoveredFound || !stopped || stop.Producer != p.identity || job.State != jobfiles.StateCancelled {
			return admissionConflict("child_archived_recovery", "The retained child assignment is archived. Unarchive it before requesting new child control.")
		}
		projected, found = recovered, true
	}
	if !found || !reflect.DeepEqual(projected.Admission, retained.Admission) || !reflect.DeepEqual(projected.Command, retained.Command) {
		return admissionConflict("child_stop_assignment_changed", "The retained child assignment differs from its loaded owner. Refresh and retry.")
	}
	return nil
}
