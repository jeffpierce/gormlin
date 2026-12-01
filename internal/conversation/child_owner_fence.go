package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginFreshChildOperation fences the minted ID before an owner records it.
// The envelope must still be absent; WriteIfAbsent performs the final create.
func (s *Store) beginFreshChildOperation(ctx context.Context, origin seam.OpaqueID) (func(), error) {
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(origin))
	if err != nil {
		return nil, err
	}
	if err = s.homes.Jobs.CheckFreshIdentity(string(origin)); err != nil {
		finish()
		return nil, fmt.Errorf("check new child identity: %w", err)
	}
	return finish, nil
}

// beginParentChildOperation protects the exact retained parent identity while
// a new descendant can become an obligation of that parent.
func (s *Store) beginParentChildOperation(ctx context.Context, id seam.OpaqueID, parent seam.ConversationCoordinate) (func(), error) {
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return nil, err
	}
	finishControl, err := beginPendingSensitiveChildControl(root, id)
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
	finish, err = s.homes.Jobs.BeginOwnerOperation(ctx, string(id))
	if err != nil {
		return nil, err
	}
	if err = s.validateRetainedParentChild(id, parent); err != nil {
		return nil, err
	}
	registered = true
	return func() { defer finishControl(); finish() }, nil
}

func (s *Store) validateRetainedParentChild(id seam.OpaqueID, parent seam.ConversationCoordinate) error {
	root, err := s.childCapturePendingRoot()
	if err != nil {
		return err
	}
	if err = checkPendingChildCaptureOrigin(root, id); err != nil {
		return err
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(id))
	if err != nil {
		return fmt.Errorf("read retained parent child assignment: %w", err)
	}
	var rec childOriginRecord
	if archived || job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID != id {
		return admissionConflict("parent_work_origin_unavailable", "The parent child assignment is not an active, readable retained job.")
	}
	a := rec.Admission
	if !((a.Destination.ConversationID == parent.ConversationID && a.Destination.StandingAgentID == parent.StandingAgentID) ||
		(a.Child.ConversationID == parent.ConversationID && a.Child.StandingAgentID == parent.StandingAgentID)) {
		return conversationMissing("parent_work_origin_scope")
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	st.mu.Lock()
	projected, found := st.origins[id]
	st.mu.Unlock()
	if err = checkPendingChildCaptureOrigin(root, id); err != nil {
		return err
	}
	if !found || !reflect.DeepEqual(projected.Admission, rec.Admission) || !sameChildCommand(projected, rec) {
		return admissionConflict("parent_work_origin_changed", "The parent child assignment changed; retry.")
	}
	return nil
}

// beginChildCaptureOperation covers capture, permanent-refusal settlement,
// and their callbacks. The registration itself does not prove durable closure.
func (s *Store) beginChildCaptureOperation(ctx context.Context, root string, producer *WorkProducer, command seam.ChildResultCaptureCommand) (func(), error) {
	if s.homes == nil || s.homes.Jobs == nil {
		return nil, fmt.Errorf("child assignment storage is unavailable")
	}
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(command.ChildWorkOriginID))
	if err != nil {
		return nil, err
	}
	projectionChanged := false
	for {
		pending, found, pendingErr := tryClaimPendingChildCapture(ctx, root, producer.identity, command)
		if pending != nil {
			pending.release()
		}
		if found && pendingErr != nil {
			if err = s.waitForPendingChildCapture(ctx, root, producer.identity, command); err != nil {
				finish()
				return nil, err
			}
			continue
		}
		if pendingErr != nil {
			finish()
			return nil, pendingErr
		}
		if found {
			finish()
			return nil, pendingCaptureConflict()
		}

		projectionChanged = false
		childCloseoutMu.Lock()
		pending, found, pendingErr = tryClaimPendingChildCapture(ctx, root, producer.identity, command)
		if pending != nil {
			pending.release()
		}
		if found && pendingErr != nil {
			childCloseoutMu.Unlock()
			if err = s.waitForPendingChildCapture(ctx, root, producer.identity, command); err != nil {
				finish()
				return nil, err
			}
			continue
		}
		if pendingErr != nil {
			err = pendingErr
		} else if found {
			err = pendingCaptureConflict()
		} else {
			err = s.validateRetainedChildCapture(producer, command, &projectionChanged)
		}
		childCloseoutMu.Unlock()
		break
	}
	if projectionChanged {
		notifyState(seam.StateTopicJobs, seam.StateScopeGlobal, 0)
	}
	if err != nil {
		finish()
		return nil, err
	}
	return finish, nil
}

// validateRetainedChildCapture runs after owner registration. The immutable
// assignment must match both the exact producer and the process projection.
func (s *Store) validateRetainedChildCapture(producer *WorkProducer, command seam.ChildResultCaptureCommand, projectionChanged *bool) error {
	origin := command.ChildWorkOriginID
	job, _, err := s.homes.Jobs.ReadRetained(string(origin))
	if err != nil {
		return fmt.Errorf("read retained child assignment: %w", err)
	}
	var retained childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &retained) != nil || retained.Admission.WorkOriginID != origin {
		return fmt.Errorf("retained child assignment has inconsistent identity")
	}
	if retained.Admission.Producer != producer.identity {
		return admissionProtocol("child_result_producer_mismatch", "The child assignment belongs to a different work producer.")
	}
	st, err := s.children()
	if err != nil {
		return err
	}
	st.mu.Lock()
	projected, found := st.origins[origin]
	if !found {
		projected, found = st.recoveredOrigins[origin]
	}
	st.mu.Unlock()
	if !found || !reflect.DeepEqual(projected.Admission, retained.Admission) || !sameChildCommand(projected, retained) {
		return admissionConflict("retained_child_changed", "The child assignment changed while the result was being captured. Retry after recovery.")
	}
	var saved *seam.ChildResultObservation
	for i := range retained.Results {
		obs := &retained.Results[i]
		if obs.Source.Kind != command.Source.Kind || obs.Source.ReceiptID != command.Source.ReceiptID {
			continue
		}
		if saved != nil || obs.Source != command.Source || obs.SchemaVersion != seam.ChildResultSchema || obs.ResultID == "" || obs.ReceiptID == "" || obs.ResultSequence < 1 ||
			obs.ChildWorkOriginID != origin || obs.Producer != producer.identity || obs.Child != retained.Admission.Child || obs.Parent != retained.Admission.Destination || !validChildOutcome(obs.Outcome) {
			return admissionConflict("retained_child_result_changed", "The retained child result has inconsistent source or owner identity.")
		}
		saved = obs
	}
	st.mu.Lock()
	current, inMemory := st.resultForSourceLocked(origin, command.Source)
	if inMemory && (current.Source != command.Source || (saved != nil && current.ResultID != saved.ResultID)) {
		st.mu.Unlock()
		return admissionConflict("retained_child_result_changed", "The child result in memory and the one in the job file are different results for the same source.")
	}
	if saved != nil {
		if current, ok := st.results[saved.ResultID]; ok {
			left, leftErr := json.Marshal(current)
			right, rightErr := json.Marshal(*saved)
			if leftErr != nil || rightErr != nil || !bytes.Equal(left, right) {
				st.mu.Unlock()
				return admissionConflict("retained_child_result_changed", "The retained child result differs from its current projection.")
			}
		} else {
			st.results[saved.ResultID] = *saved
			*projectionChanged = true
			if saved.ResultSequence > st.resultSeq {
				st.resultSeq = saved.ResultSequence
			}
		}
	}
	st.mu.Unlock()
	if inMemory && saved == nil {
		// Captured, but its job file write failed earlier. Memory is the truth;
		// write the record again in the background and carry on.
		s.log.Info("conversation.child.result_not_in_job_file", "module", "conversation", "result_id", safeLogID(current.ResultID),
			"child_origin_id", safeLogID(origin), "effect", "capture continues from the result in memory; the job file write is retried in the background")
		s.persistChildResultLater(current)
	}
	return nil
}

// verifyRetainedChildResult compares the full encoded observation, not just a
// result ID, before any publication effect is prepared or resumed. A result the
// job file does not hold (its capture write failed) is written first; if that
// fails too, publication goes on from the result in memory.
func (s *Store) verifyRetainedChildResult(ctx context.Context, obs seam.ChildResultObservation) error {
	s.keepChildResultRetained(ctx, obs)
	job, _, err := s.homes.Jobs.ReadRetained(string(obs.ChildWorkOriginID))
	if err != nil {
		return fmt.Errorf("read child result for publication: %w", err)
	}
	var rec childOriginRecord
	if job.Kind != childJobKind || json.Unmarshal(job.Body, &rec) != nil || rec.Admission.WorkOriginID != obs.ChildWorkOriginID || rec.Admission.Producer != obs.Producer {
		return admissionConflict("child_publication_result_changed", "The retained child assignment no longer matches this result.")
	}
	var saved *seam.ChildResultObservation
	for i := range rec.Results {
		if rec.Results[i].ResultID == obs.ResultID {
			if saved != nil {
				return admissionConflict("child_publication_result_changed", "The retained child result is duplicated; publication needs repair.")
			}
			saved = &rec.Results[i]
		}
	}
	if saved == nil {
		return nil
	}
	want, wantErr := json.Marshal(obs)
	got, gotErr := json.Marshal(*saved)
	if wantErr != nil || gotErr != nil || !bytes.Equal(want, got) {
		return admissionConflict("child_publication_result_changed", "The child result in the job file differs from the one being published.")
	}
	return nil
}
