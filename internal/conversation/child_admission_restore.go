package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restoreChildAssignment never replaces a retained envelope. An archived
// assignment is projected only for exact recovery reads, not active roster or
// automatic pending-result delivery.
func (s *Store) restoreChildAssignment(ctx context.Context, expected childOriginRecord) error {
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	qualifyFreshWorkOriginRestore(ctx, expected.Admission.WorkOriginID)
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return err
	}
	if err = checkPendingChildCaptureOrigin(root, expected.Admission.WorkOriginID); err != nil {
		return err
	}
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(expected.Admission.WorkOriginID))
	if err != nil {
		return err
	}
	defer finish()
	st, err := s.children()
	if err != nil {
		return err
	}
	body, err := json.Marshal(expected)
	if err != nil {
		return fmt.Errorf("encode retained child assignment: %w", err)
	}
	a := expected.Admission
	newJob := jobfiles.Job{ID: string(a.WorkOriginID), Kind: childJobKind, Title: expected.Command.Title,
		State: jobfiles.StateRunning, Owner: jobfiles.Owner{ConversationID: string(a.Source.ConversationID), StandingAgentID: string(a.Child.StandingAgentID)}, CreatedAt: a.CreatedAt, Body: body}
	childJobMu.Lock()
	locked := true
	var notify func()
	defer func() {
		if locked {
			childJobMu.Unlock()
		}
		if notify != nil {
			finishAfterStateNotifications(ctx, notify)
		}
	}()
	job, archived, err := s.homes.Jobs.ReadRetained(newJob.ID)
	created := false
	if errors.Is(err, os.ErrNotExist) {
		if err = ctx.Err(); err == nil {
			created, err = s.homes.Jobs.WriteIfAbsentDeferred(newJob, &notify)
		}
		if err == nil && !created {
			job, archived, err = s.homes.Jobs.ReadRetained(newJob.ID)
		}
	}
	if err == nil && created {
		job = newJob
	}
	var retained childOriginRecord
	if err == nil {
		if job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil {
			err = fmt.Errorf("retained child assignment %s is unreadable or has another kind", newJob.ID)
		} else if !reflect.DeepEqual(retained.Admission, expected.Admission) || !reflect.DeepEqual(retained.Command, expected.Command) ||
			(expected.Delivery != nil && !reflect.DeepEqual(retained.Delivery, expected.Delivery)) {
			err = admissionConflict("retained_child_changed", "The retained child assignment differs from the owner's exact admission.")
		} else if !created {
			if invalid := validateArchiveChildRecord(job, retained); invalid != nil {
				err = fmt.Errorf("retained child assignment %s is inconsistent: %w", newJob.ID, invalid)
			}
			if failureErr := validateRetainedChildRefusals(retained); failureErr != nil {
				err = fmt.Errorf("retained child assignment %s has inconsistent failure facts: %w", newJob.ID, failureErr)
			}
		}
	}
	childJobMu.Unlock()
	locked = false
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = checkPendingChildCaptureOrigin(root, expected.Admission.WorkOriginID); err != nil {
		return err
	}
	st.mu.Lock()
	if archived {
		if _, active := st.origins[a.WorkOriginID]; active {
			st.mu.Unlock()
			return admissionConflict("retained_child_placement_changed", "The child's archived placement is still being reconciled. Retry recovery.")
		}
		if _, ok := st.recoveredOrigins[a.WorkOriginID]; !ok {
			if err = validateRecoveredChildCollisions(st, retained); err == nil {
				_, _, err = st.adoptChildRecords(&retained)
			}
			if err == nil {
				st.adoptQuietRecords(&retained)
				if st.recoveredOrigins == nil {
					st.recoveredOrigins = make(map[seam.OpaqueID]childOriginRecord)
				}
				st.recoveredOrigins[a.WorkOriginID] = retained
			}
		}
		st.mu.Unlock()
		return err
	}
	if existing, ok := st.origins[a.WorkOriginID]; ok {
		st.mu.Unlock()
		if !reflect.DeepEqual(existing.Admission, expected.Admission) || !reflect.DeepEqual(existing.Command, expected.Command) {
			return admissionConflict("retained_child_changed", "The live child assignment differs from its retained admission.")
		}
		return nil
	}
	if _, _, err = st.adoptChildRecords(&retained); err == nil {
		st.adoptQuietRecords(&retained)
		st.origins[a.WorkOriginID] = retained
	}
	st.mu.Unlock()
	if err != nil {
		return err
	}
	registerChildWorkOrigin(retained)
	recordChildWorkOrigin(a)
	return nil
}

func validateRecoveredChildCollisions(st *childState, rec childOriginRecord) error {
	for _, result := range rec.Results {
		if existing, ok := st.results[result.ResultID]; ok && !reflect.DeepEqual(existing, result) {
			return admissionConflict("retained_child_result_conflict", "The retained child result conflicts with another loaded result.")
		}
	}
	for _, publication := range rec.Publications {
		if existing, ok := st.published[publication.ResultID]; ok && !reflect.DeepEqual(existing, publication) {
			return admissionConflict("retained_child_publication_conflict", "The retained child publication conflicts with another loaded publication.")
		}
	}
	for _, quiet := range rec.Quiet {
		if existing, ok := st.quiet[quiet.ResultID]; ok && !reflect.DeepEqual(existing, quiet) {
			return admissionConflict("retained_child_quiet_conflict", "The retained child disposition conflicts with another loaded disposition.")
		}
	}
	for _, progress := range rec.PublicationProgress {
		if existing, ok := st.progress[progress.Publication.ResultID]; ok {
			// restarted is an in-memory marker, not part of the saved fact.
			existing.restarted = false
			progress.restarted = false
			if !reflect.DeepEqual(existing, progress) {
				return admissionConflict("retained_child_progress_conflict", "The retained child publication progress conflicts with another loaded record.")
			}
		}
	}
	return nil
}
