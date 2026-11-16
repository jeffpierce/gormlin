package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// PrepareAbsentJob freezes the exact envelope a caller can retain for
// reconciliation if a subsequent create has an uncertain outcome. The
// caller must keep the returned value and its body unchanged.
func PrepareAbsentJob(job Job) Job {
	now := time.Now().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	} else {
		job.CreatedAt = job.CreatedAt.UTC()
	}
	job.UpdatedAt = now
	job.Body = append([]byte(nil), job.Body...)
	// filestore indents the full envelope, including RawMessage. Normalize
	// before the caller saves the attempted value so a readback compares to
	// the precise representation that writer will publish.
	if raw, err := json.MarshalIndent(job, "", "  "); err == nil {
		var normalized Job
		if json.Unmarshal(raw, &normalized) == nil {
			return normalized
		}
	}
	return job
}

// CreateIfAbsentAtStamp atomically joins a prior retained inventory snapshot
// with creation of one exact prepared job. The stamp covers mutations made
// through this Store only. A false attempted result proves the writer was not
// called; once attempted is true, an error or panic leaves the outcome
// uncertain and the caller must reconcile the original prepared envelope.
// Cancellation is checked immediately before the write; cancellation after
// that point does not replace the writer's actual outcome.
func (s *Store) CreateIfAbsentAtStamp(ctx context.Context, expected RetainedStamp, prepared Job) (created, attempted bool, err error) {
	if ctx == nil {
		return false, false, errors.New("job creation requires a context")
	}
	if err = ctx.Err(); err != nil {
		return false, false, err
	}
	_, err = path(prepared.ID)
	if err != nil {
		return false, false, err
	}
	if prepared.Kind == "" || prepared.State == "" || prepared.CreatedAt.IsZero() || prepared.UpdatedAt.IsZero() {
		return false, false, errors.New("prepared job is missing its kind, state or timestamps")
	}
	finish, err := s.beginUse()
	if err != nil {
		return false, false, err
	}
	defer finish()
	prepared.Body = append([]byte(nil), prepared.Body...)
	if err = validateEnvelopeWrite(prepared); err != nil {
		return false, false, err
	}
	s.mu.Lock()
	defer func() {
		if attempted && !created {
			// A writer error or panic may still have published the envelope.
			s.active = nil
		}
		s.mu.Unlock()
		if attempted {
			s.changed(prepared.Kind)
		}
		if created {
			s.log.Info("job file created after retained snapshot", "module", "jobs", "job_id", prepared.ID, "kind", prepared.Kind, "state", prepared.State)
		}
	}()
	if err = s.authorizeKindMutationLocked(prepared.Kind, prepared.ID, nil); err != nil {
		return false, false, err
	}
	if err = ctx.Err(); err != nil {
		return false, false, err
	}
	if err = s.checkEnvelopeAdmissionLocked(prepared.ID); err != nil {
		return false, false, err
	}
	if expected.Epoch == "" || expected.Epoch != s.retainedEpoch || expected.Revision != s.retainedRevision {
		return false, false, ErrRetainedChanged
	}
	if _, deleted := s.retired[prepared.ID]; deleted {
		return false, false, fmt.Errorf("job %s was deleted; stale owner cannot recreate it", prepared.ID)
	}
	home, err := s.uniqueLocked(prepared.ID, ".json")
	if err != nil {
		return false, false, err
	}
	if home != "" {
		return false, false, nil
	}
	if err = s.rejectOrphanSidecarsLocked(prepared.ID); err != nil {
		return false, false, err
	}
	if err = ctx.Err(); err != nil {
		return false, false, err
	}
	// Invalidate before I/O, including errors or a panic after publication.
	s.noteFinalizationMutationLocked(prepared.ID)
	s.noteRetainedChangeLocked(prepared.ID)
	s.inventoryVersion++
	attempted = true
	if err = s.writeEnvelopeLocked(Folder, prepared); err != nil {
		return false, true, fmt.Errorf("create job %s could not be confirmed: %w", prepared.ID, err)
	}
	if s.active != nil {
		s.active[prepared.ID] = cloneJob(prepared)
	}
	s.completeEnvelopeWriteLocked(prepared.ID)
	created = true
	return true, true, nil
}
