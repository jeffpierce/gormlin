package onboardinglocal

import "github.com/jeffpierce/gormlin/internal/jobfiles"

// setupPinRelease reserves one admission's pin until its nonblocking release
// finishes. A reservation without an attempt belongs to the active admission.
type setupPinRelease struct {
	ticket      *setupReleaseTicket
	ownerTicket *setupReleaseTicket
	candidate   *jobfiles.Job
	attempt     *setupPinnedAttempt
	owner       *setupOwnerLease
	reservation *jobfiles.FinalizationRelease
	ready       bool
	retrying    bool
}

// handoffSetupPinRelease transfers the exact pin before attempting release.
// A busy pin remains reachable for a later explicit retry.
func (m *Manager) handoffSetupPinRelease(slot *setupPinRelease, attempt *setupPinnedAttempt) bool {
	m.mu.Lock()
	if m.setupPinRelease != slot {
		m.mu.Unlock()
		panic("onboarding: setup pin release reservation lost")
	}
	slot.attempt = attempt
	slot.ready = true
	m.bumpSetupProjection()
	m.mu.Unlock()
	pending := m.trySetupPinRelease()
	if pending {
		m.changedGlobal()
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			m.log.Warn("onboarding setup pin release remains pending after shutdown", "module", "onboarding.local", "cause_type", "setup_release_pending", "resource_retained", true)
		}
	}
	return pending
}

// trySetupPinRelease never waits for Jobs or calls observers while holding
// Manager locks. True means a pin remains retained or another retry owns it.
func (m *Manager) trySetupPinRelease() bool {
	m.mu.Lock()
	store := m.setupJobs
	m.mu.Unlock()
	// Jobs may still own a previously transferred slot after its immediate
	// release encountered contention. Drain opportunistically without holding
	// an owner lock; active, untransferred slots are expected to remain busy.
	if store != nil {
		_ = store.TryDrainFinalizationReleases()
	}
	m.mu.Lock()
	slot := m.setupPinRelease
	if slot == nil || !slot.ready {
		m.mu.Unlock()
		return false
	}
	if slot.retrying {
		m.mu.Unlock()
		return true
	}
	slot.retrying = true
	attempt := slot.attempt
	owner := slot.owner
	reservation := slot.reservation
	m.mu.Unlock()
	var err error
	if attempt != nil {
		_, err = attempt.transferRelease()
	} else if reservation != nil {
		if err = reservation.FinishHandoff(); err == nil {
			if err = reservation.Transfer(); err == nil {
				err = reservation.TryRelease()
			}
		}
	}
	if owner != nil {
		_, ownerErr := owner.transferRelease()
		if err == nil {
			err = ownerErr
		}
	}
	m.mu.Lock()
	if m.setupPinRelease != slot {
		m.mu.Unlock()
		panic("onboarding: setup pin release owner changed")
	}
	slot.retrying = false
	if err == nil {
		m.setupPinRelease = nil
		m.retireSetupReleaseTicketLocked(slot.ticket)
		if slot.owner != nil {
			m.retireSetupReleaseTicketLocked(slot.owner.ticket)
		}
		m.setupReleaseReconciling++
		m.bumpSetupProjection()
	}
	m.mu.Unlock()
	if err == nil {
		m.changedGlobal()
		m.mu.Lock()
		m.setupReleaseReconciling--
		m.mu.Unlock()
		m.wakeExistingSetupReleaseWatcher()
		m.tryFinishStateProducers()
	} else {
		m.wakeSetupReleaseWatcher()
	}
	return err != nil
}
