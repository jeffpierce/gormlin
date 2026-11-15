package onboardinglocal

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// The command reservation also exists during replay. Publish a separate exact
// candidate only for a new create, before its writer may expose a row.
func (m *Manager) prepareSetupAdmission(ctx context.Context, write *setupPinnedAttempt, slot *setupPinRelease, prepared jobfiles.Job, stamp jobfiles.RetainedStamp, live *uint64) error {
	if write == nil || slot == nil || live == nil {
		return errors.New("setup admission candidate is unavailable")
	}
	if err := write.setPrepared(prepared); err != nil {
		return err
	}
	if write.store == nil {
		return errors.New("setup admission storage is unavailable")
	}
	observed, err := write.store.TryRetainedStamp(ctx)
	if err != nil || observed != stamp {
		return errors.New("setup admission storage changed or is busy")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.setupProjectionVersion()
	if !ok || m.closed || !m.setupAdmission || m.setupPinRelease != slot || slot.ticket == nil || slot.ticket.op == nil ||
		slot.ticket.op.setupJobID != prepared.ID || m.setupAdmissionJob != prepared.ID || current != *live || slot.candidate != nil {
		return errors.New("setup admission candidate changed")
	}
	copy := write.prepared
	copy.Body = append([]byte(nil), copy.Body...)
	slot.candidate = &copy
	m.bumpSetupProjection()
	*live, ok = m.setupProjectionVersion()
	if !ok {
		return errors.New("setup admission projection is unavailable")
	}
	return nil
}

// Caller holds m.mu. A command reservation alone does not own a retained row.
func (m *Manager) ownsSetupAdmissionCandidateLocked(job jobfiles.Job, body setupJobBody) bool {
	slot := m.setupPinRelease
	if !m.setupAdmission || m.setupAdmissionJob != job.ID || slot == nil || slot.candidate == nil || slot.ticket == nil {
		return false
	}
	op := slot.ticket.op
	return op != nil && op.kind == "embedding_setup" && op.setupJobID == job.ID && op.principalID == body.PrincipalID &&
		op.id == body.CommandID && op.consent == body.Consent.toSeam() && sameSetupJobEnvelope(job, *slot.candidate)
}
