package onboardinglocal

import (
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainUncertainSetupAdmission owns the exact attempted envelope and lease;
// it deliberately never starts the setup worker or an external effect.
func (m *Manager) retainUncertainSetupAdmission(op *operation, prepared jobfiles.Job, attempt *setupPinnedAttempt, slot *setupPinRelease) {
	prepared.Body = append([]byte(nil), prepared.Body...)
	op.cancel()
	m.mu.Lock()
	// Publish the operation and transfer its owner under the same lock so a
	// racing Close always finds either the admission slot or the operation.
	if m.setupPinRelease == slot {
		slot.owner = nil
	}
	if op.setupAdmissionPin == attempt && op.setupAdmissionEnvelope != nil {
		m.mu.Unlock()
		return
	}
	op.setupAdmissionEnvelope = &prepared
	op.setupAdmissionPin = attempt
	op.setupPersistError = true
	op.view.Status, op.view.Cause, op.view.ObservedAt = seam.LocalModelInterrupted, "persistence_unconfirmed", now()
	select {
	case <-op.done:
	default:
		close(op.done)
	}
	m.seq++
	op.seq = m.seq
	m.ops[op.setupJobID] = op
	m.bumpSetupProjection()
	m.mu.Unlock()
	m.changedOperation(op)
}

func (m *Manager) pendingSetupAdmission(principal seam.OpaqueID, jobID string) (jobfiles.Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op := m.ops[jobID]
	if op == nil || op.principalID != principal || op.setupJobID != jobID || op.setupAdmissionEnvelope == nil || op.setupAdmissionPin == nil || op.setupLease == nil {
		return jobfiles.Job{}, false
	}
	job := *op.setupAdmissionEnvelope
	job.Body = append([]byte(nil), job.Body...)
	return job, true
}

// pendingSetupAdmissions is intentionally bounded: a second uncertain owner
// is an inconsistency, never a reason to omit either record.
func (m *Manager) pendingSetupAdmissions() ([]jobfiles.Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var jobs []jobfiles.Job
	for key, op := range m.ops {
		if op == nil {
			continue
		}
		if (op.setupAdmissionEnvelope == nil) != (op.setupAdmissionPin == nil) {
			return nil, false
		}
		if op.setupAdmissionEnvelope == nil {
			continue
		}
		job := *op.setupAdmissionEnvelope
		if op.setupLease == nil || op.setupAdmissionPin == nil || key != job.ID || op.setupJobID != job.ID || job.ID != setupJobID(op.principalID, op.id) || len(jobs) != 0 {
			return nil, false
		}
		job.Body = append([]byte(nil), job.Body...)
		jobs = append(jobs, job)
	}
	return jobs, true
}
