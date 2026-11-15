package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/jobfiles"

// requestSetupShutdownHandoffs records transfer intent without claiming the
// worker has finished. The bound worker alone acknowledges its last use.
// Uncertain admissions keep their pin and owner unacknowledged until their
// exact outcome is reconciled.
func (m *Manager) requestSetupShutdownHandoffs() bool {
	m.mu.Lock()
	seen := make(map[*jobfiles.FinalizationRelease]struct{})
	add := func(release *jobfiles.FinalizationRelease) {
		if release != nil {
			seen[release] = struct{}{}
		}
	}
	if slot := m.setupPinRelease; slot != nil {
		add(slot.reservation)
		if slot.owner != nil {
			add(slot.owner.reservation)
		}
	}
	for release := range m.setupAuxHandoffs {
		add(release)
	}
	for _, op := range m.ops {
		if op == nil || op.kind != "embedding_setup" {
			continue
		}
		if op.setupLease != nil {
			add(op.setupLease.reservation)
		}
		if op.setupAdmissionPin != nil {
			add(op.setupAdmissionPin.release)
		}
	}
	m.mu.Unlock()
	pending := false
	for release := range seen {
		if release.Transfer() != nil {
			pending = true
		}
	}
	return pending
}
