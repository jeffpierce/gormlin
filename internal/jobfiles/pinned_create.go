package jobfiles

import (
	"context"
	"errors"
	"fmt"
)

// CreateIfAbsentAtStampPinned binds the first create attempt to a pin acquired
// before I/O. The owner retains prepared and pin through any uncertain result;
// the notification slot must be flushed outside owner locks, including panic.
func (s *Store) CreateIfAbsentAtStampPinned(ctx context.Context, expected RetainedStamp, prepared Job, pin *FinalizationPin, notify *func()) (created, attempted bool, err error) {
	return s.createPinnedWithInspector(ctx, expected, prepared, pin, notify, s.inspectPinnedAbsent)
}

func (s *Store) createPinnedWithInspector(ctx context.Context, expected RetainedStamp, prepared Job, pin *FinalizationPin, notify *func(), inspect func(string) (bool, error)) (created, attempted bool, err error) {
	if ctx == nil || notify == nil {
		return false, false, errors.New("pinned creation requires a context and notification slot")
	}
	*notify = nil
	if err = ctx.Err(); err != nil {
		return false, false, err
	}
	done := ctx.Done()
	_, err = path(prepared.ID)
	if err != nil {
		return false, false, err
	}
	if prepared.Kind == "" || prepared.State == "" || prepared.CreatedAt.IsZero() || prepared.UpdatedAt.IsZero() {
		return false, false, errors.New("prepared job is missing its kind, state or timestamps")
	}
	if err = validateEnvelopeWrite(prepared); err != nil {
		return false, false, err
	}
	finishNotice, err := s.beginUse()
	if err != nil {
		return false, false, err
	}
	transferred := false
	defer func() {
		if !transferred {
			finishNotice()
		}
	}()
	finish, err := s.BeginOwnerOperation(ctx, prepared.ID)
	if err != nil {
		return false, false, err
	}
	defer finish()
	if err = pin.lockAttempt(ctx, s, prepared.ID); err != nil {
		return false, false, err
	}
	committed := false
	cancellationCause := false
	var entry *uncertainEnvelope
	defer func() {
		if entry != nil && !attempted {
			entry.inFlight = false
			s.completeEnvelopeWriteLocked(prepared.ID)
		}
		if attempted && !committed {
			s.active = nil
		}
		pin.unlockAttempt(s)
		if cancellationCause {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
	}()
	if err = s.authorizeKindMutationLocked(prepared.Kind, prepared.ID, nil); err != nil {
		return false, false, err
	}
	if expected.Epoch == "" || expected.Epoch != s.retainedEpoch || expected.Revision != s.retainedRevision {
		return false, false, ErrRetainedChanged
	}
	if _, deleted := s.retired[prepared.ID]; deleted {
		return false, false, fmt.Errorf("job %s was deleted; stale owner cannot recreate it", prepared.ID)
	}
	entry, err = s.installEnvelopeAttemptLocked(Folder, prepared, nil, pin)
	if err != nil {
		return false, false, err
	}
	entry.inFlight = true
	present, err := s.inspectPinnedAbsentOutsideRootLocked(prepared.ID, inspect)
	if err != nil {
		return false, false, err
	}
	if present {
		return false, false, nil
	}
	if expected.Epoch != s.retainedEpoch || expected.Revision != s.retainedRevision {
		return false, false, ErrRetainedChanged
	}
	select {
	case <-done:
		cancellationCause = true
		return false, false, context.Canceled
	default:
	}
	if err = pin.advanceAttemptLocked(s); err != nil {
		return false, false, err
	}
	entry.revision = pin.revision
	prepared.Body = append([]byte(nil), prepared.Body...)
	s.noteRetainedChangeLocked(prepared.ID)
	s.inventoryVersion++
	*notify = func() {
		defer finishNotice()
		s.changed(prepared.Kind)
		if committed {
			s.log.Info("job file created after retained snapshot", "module", "jobs", "job_id", prepared.ID, "kind", prepared.Kind, "state", prepared.State)
		}
	}
	transferred = true
	attempted = true
	if err = s.writeInstalledEnvelopeOutsideRootLocked(entry); err != nil {
		return false, true, fmt.Errorf("create job %s could not be confirmed: %w", prepared.ID, err)
	}
	if s.active != nil {
		s.active[prepared.ID] = cloneJob(prepared)
	}
	s.completeEnvelopeWriteLocked(prepared.ID)
	committed = true
	return true, true, nil
}
