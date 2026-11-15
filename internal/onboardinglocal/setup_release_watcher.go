package onboardinglocal

import (
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Credits are reserved before a setup can acquire an exact Jobs reservation.
// This bound includes completed slots awaiting Manager reconciliation, which
// can otherwise outnumber Jobs' 64 currently live reservations.
const setupReleaseWatchCapacity = 64

type setupReleaseTicket struct {
	reservation *jobfiles.FinalizationRelease
	slot        *setupPinRelease
	owner       *setupOwnerLease
	op          *operation
	diagnosed   bool
}

// One Manager-owned observer watches at most 64 exact completion channels.
// All fields except wake are protected by Manager.mu.
type setupReleaseWatcher struct {
	wake    chan struct{}
	tickets map[*setupReleaseTicket]struct{}
}

func (m *Manager) reserveSetupReleaseTicketLocked(slot *setupPinRelease) *setupReleaseTicket {
	w := m.setupReleaseWatcher
	if w == nil {
		w = &setupReleaseWatcher{wake: make(chan struct{}, 1), tickets: make(map[*setupReleaseTicket]struct{})}
		m.setupReleaseWatcher = w
		go m.runSetupReleaseWatcher(w)
	}
	if len(w.tickets) >= setupReleaseWatchCapacity {
		return nil
	}
	ticket := &setupReleaseTicket{slot: slot}
	w.tickets[ticket] = struct{}{}
	return ticket
}

func (m *Manager) retireSetupReleaseTicketLocked(ticket *setupReleaseTicket) {
	if ticket == nil || m.setupReleaseWatcher == nil {
		return
	}
	delete(m.setupReleaseWatcher.tickets, ticket)
	m.signalSetupReleaseWatcherLocked()
}

func (m *Manager) signalSetupReleaseWatcherLocked() {
	if w := m.setupReleaseWatcher; w != nil {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) wakeSetupReleaseWatcher() {
	m.mu.Lock()
	m.signalSetupReleaseWatcherLocked()
	m.mu.Unlock()
}

func (m *Manager) wakeExistingSetupReleaseWatcher() { m.wakeSetupReleaseWatcher() }

func setupReleaseDone(slot *jobfiles.FinalizationRelease) bool {
	if slot == nil {
		return true
	}
	select {
	case <-slot.Done():
		return true
	default:
		return false
	}
}

// nextSetupReleaseWatch returns at most 64 open Done channels. Completed
// tickets whose caller still owns a claim are omitted until that caller wakes
// the observer after clearing its retrying/releasing flag.
func (m *Manager) nextSetupReleaseWatch(w *setupReleaseWatcher) ([]reflect.SelectCase, bool, bool, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setupReleaseWatcher != w {
		return nil, false, false, false
	}
	if len(w.tickets) == 0 {
		m.setupReleaseWatcher = nil
		return nil, false, false, false
	}
	cases := []reflect.SelectCase{{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(w.wake)}}
	seen := make(map[*jobfiles.FinalizationRelease]struct{}, len(w.tickets))
	addOpen := func(slot *jobfiles.FinalizationRelease) {
		if slot == nil || setupReleaseDone(slot) {
			return
		}
		if _, exists := seen[slot]; !exists {
			seen[slot] = struct{}{}
			cases = append(cases, reflect.SelectCase{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(slot.Done())})
		}
	}
	diagnose := false
	markUnreconciled := func(ticket *setupReleaseTicket) {
		if !ticket.diagnosed {
			ticket.diagnosed = true
			diagnose = true
		}
	}
	for ticket := range w.tickets {
		if ticket.reservation == nil {
			continue
		}
		if !setupReleaseDone(ticket.reservation) {
			addOpen(ticket.reservation)
			continue
		}
		if ticket.owner != nil && ticket.op != nil &&
			(m.ops[ticket.op.setupJobID] != ticket.op || ticket.op.setupLease != ticket.owner) &&
			(ticket.slot == nil || m.setupPinRelease != ticket.slot || ticket.slot.owner != ticket.owner) {
			// An unexpected replacement cannot authorize retiring either the
			// old producer or the new owner. Keep the exact ticket visible.
			markUnreconciled(ticket)
			continue
		}
		if ticket.owner != nil && ticket.op != nil && m.ops[ticket.op.setupJobID] == ticket.op && ticket.op.setupLease == ticket.owner {
			if ticket.owner.ticket != ticket || ticket.owner.reservation != ticket.reservation {
				markUnreconciled(ticket)
				continue
			}
			if !setupAdmissionReleaseMatches(ticket.op, ticket.owner) {
				markUnreconciled(ticket)
				continue
			}
			if !setupReleaseDone(ticket.op.setupAdmissionRelease) {
				addOpen(ticket.op.setupAdmissionRelease)
				continue
			}
			if ticket.owner.releasing || !m.setupLeaseRetirableLocked(ticket.op) {
				continue
			}
			if !m.retireDrainedSetupOwnerLocked(ticket.op, ticket.owner, true) {
				// An invalid scope remains retained; do not spin or discard it.
				markUnreconciled(ticket)
				continue
			}
			return nil, true, false, diagnose
		}
		if slot := ticket.slot; slot != nil && m.setupPinRelease == slot {
			if !slot.ready || slot.retrying {
				continue
			}
			if slot.ticket == nil || slot.reservation == nil || slot.ticket.reservation != slot.reservation ||
				(slot.attempt != nil && slot.attempt.release != slot.reservation) ||
				(slot.owner != nil && (slot.owner.ticket == nil || slot.owner.ticket != slot.ownerTicket || slot.owner.ticket.reservation != slot.owner.reservation)) {
				markUnreconciled(ticket)
				continue
			}
			if !setupReleaseDone(slot.reservation) || (slot.owner != nil && !setupReleaseDone(slot.owner.reservation)) {
				continue
			}
			m.setupPinRelease = nil
			m.retireSetupReleaseTicketLocked(slot.ticket)
			if slot.owner != nil {
				m.retireSetupReleaseTicketLocked(slot.owner.ticket)
			}
			m.setupReleaseReconciling++
			m.bumpSetupProjection()
			return nil, true, true, diagnose
		}
		// The slot was transferred to an uncertain attempt or superseded;
		// this exact reservation is complete and its credit can be reclaimed.
		m.retireSetupReleaseTicketLocked(ticket)
		return nil, true, false, diagnose
	}
	return cases, false, false, diagnose
}

func (m *Manager) runSetupReleaseWatcher(w *setupReleaseWatcher) {
	for {
		cases, progressed, global, diagnose := m.nextSetupReleaseWatch(w)
		if diagnose {
			m.log.Error("onboarding setup release scope could not be retired", "module", "onboarding.local", "cause_type", "state_delivery_unconfirmed", "resource_retained", true)
		}
		if progressed && global {
			m.changedGlobal()
			m.mu.Lock()
			m.setupReleaseReconciling--
			m.mu.Unlock()
		}
		if progressed {
			m.tryFinishStateProducers()
			continue
		}
		if len(cases) == 0 {
			m.tryFinishStateProducers()
			return
		}
		reflect.Select(cases)
	}
}
