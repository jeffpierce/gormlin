package onboardinglocal

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// scanSetupJobs qualifies the entire retained inventory before callers may
// publish a result or admit work. A broken foreign envelope cannot be safely
// assumed to belong to another kind or principal.
func (m *Manager) scanSetupJobs(ctx context.Context, visit func(jobfiles.Job, bool, setupJobBody) error) (jobfiles.RetainedStamp, error) {
	store, err := m.readSetupJobStore()
	if err != nil {
		return jobfiles.RetainedStamp{}, err
	}
	pending, valid := m.pendingSetupAdmissions()
	if !valid || len(pending) > 1 {
		return jobfiles.RetainedStamp{}, m.setupReadRefused("", "admission_candidate_unresolved", nil)
	}
	cold, epoch, valid := m.coldSetupReads()
	if !valid {
		return jobfiles.RetainedStamp{}, m.setupReadRefused("", "cold_attempts_unresolved", nil)
	}
	seenCold := make(map[string]bool, len(cold))
	seenPending := false
	stamp, err := store.ScanRetained(ctx, func(entry jobfiles.RetainedEntry) error {
		if entry.Problem != "" || entry.Err != nil {
			return m.setupReadRefused("", "retained_job_unreadable", entry.Err)
		}
		if len(pending) == 1 && entry.ID == pending[0].ID {
			if entry.Archived || !sameSetupJobEnvelope(entry.Job, pending[0]) {
				return m.setupReadRefused("", "admission_candidate_differs_from_retained", nil)
			}
			seenPending = true
		}
		if read, ok := cold[entry.ID]; ok {
			if seenCold[entry.ID] {
				return unavailableSetupStorage()
			}
			job, err := qualifyColdSetupJob(read, entry.Job, entry.Archived)
			if err != nil {
				return err
			}
			entry.Job = job
			seenCold[entry.ID] = true
		}
		if entry.Job.Kind != SetupJobKind {
			return nil
		}
		body, err := decodeSetupJob(entry.Job)
		if err != nil {
			return m.setupReadRefused("", "retained_setup_job_invalid", err)
		}
		if read, ok := cold[entry.ID]; ok && body.PrincipalID != read.principal {
			return unavailableSetupStorage()
		}
		return visit(entry.Job, entry.Archived, body)
	})
	if err != nil {
		if ctx.Err() != nil {
			return stamp, ctx.Err()
		}
		return stamp, m.setupReadRefused("", "jobs_scan_failed", err)
	}
	if len(seenCold) != len(cold) {
		return stamp, unavailableSetupStorage()
	}
	if len(pending) == 1 && !seenPending {
		body, err := decodeSetupJob(pending[0])
		if err != nil {
			return stamp, unavailableSetupStorage()
		}
		if err := visit(pending[0], false, body); err != nil {
			return stamp, err
		}
	}
	if err := ctx.Err(); err != nil {
		return stamp, err
	}
	if store.RetainedStamp() != stamp {
		return stamp, m.setupReadRefused("", "jobs_changed_during_scan", nil)
	}
	if current, ok := m.setupProjectionVersion(); !ok || current != epoch {
		return stamp, m.setupReadRefused("", "setup_changed_during_scan", nil)
	}
	return stamp, nil
}

func setupJobAfter(created time.Time, id string, before time.Time, beforeID string) bool {
	return created.After(before) || (created.Equal(before) && id > beforeID)
}
