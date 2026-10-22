package managedbroker

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"sync"
)

type liveControlState struct {
	qualified, revoked, stopRequested, steerBusy, stopBusy bool
	registrationPinned                                     bool
	pins                                                   int
	last                                                   seam.ProviderLiveState
}

var _ seam.ProviderLiveControl = (*Participant)(nil)

// RetainLiveRegistration prevents automatic participant cleanup from racing
// the adapter's exact registration removal. The returned release is single-use.
func (p *Participant) RetainLiveRegistration() (func(), error) {
	c := p.broker.owner
	c.mu.Lock()
	if p.live.registrationPinned || p.closing || p.released || p.failure != nil || p.broker.closing {
		c.mu.Unlock()
		return nil, failure("live_registration_unavailable")
	}
	p.live.registrationPinned = true
	p.live.pins++
	c.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			p.live.registrationPinned = false
			p.live.pins--
			c.signalLocked()
			c.mu.Unlock()
		})
	}, nil
}

func (p *Participant) Snapshot() seam.ProviderLiveState {
	p.broker.owner.mu.Lock()
	defer p.broker.owner.mu.Unlock()
	return p.snapshotLocked()
}

// Snapshots contain native coordinates only, never instruction bodies or mutable
// session metadata. All fields are values, so callers cannot mutate the owner.
func (p *Participant) snapshotLocked() seam.ProviderLiveState {
	s := seam.ProviderLiveState{ParticipantID: p.id, Session: seam.ProviderSession{
		ProviderSessionID: p.thread, ProviderTurnID: p.turn}, Phase: seam.ProviderLivePendingThread, Reason: "thread_pending"}
	if p.thread != "" {
		s.Phase, s.Reason = seam.ProviderLivePendingTurn, "turn_pending"
	}
	if p.live.qualified {
		s.Phase, s.Reason = seam.ProviderLiveRunning, "none"
	}
	s.CanInterrupt = p.spec.Kind == "dispatch" && !p.live.stopBusy
	s.CanSteer = p.live.qualified && !p.live.steerBusy && !p.live.stopBusy
	if p.live.stopRequested || p.interrupt != nil || p.closing {
		s.Phase, s.Reason, s.CanSteer, s.CanInterrupt = seam.ProviderLiveStopping, "stop_requested", false, false
	}
	if p.failure != nil || p.ambiguous || p.broker.err != nil {
		s.Phase, s.Reason, s.CanSteer, s.CanInterrupt = seam.ProviderLiveUncertain, "owner_uncertain", false, false
	}
	if p.terminalSeen {
		s.TerminalStatus = p.terminalStatus
		s.Phase, s.Reason, s.CanSteer, s.CanInterrupt = seam.ProviderLiveTerminal, "terminal_observed", false, false
	}
	if p.live.revoked || p.released || p.broker.closing {
		s.CanSteer, s.CanInterrupt = false, false
		if !p.terminalSeen {
			s.Phase, s.Reason = seam.ProviderLiveUncertain, "owner_unavailable"
		}
	}
	last := p.live.last
	if last.Revision == 0 || last.ParticipantID != s.ParticipantID || last.Session.ProviderSessionID != p.thread ||
		last.Session.ProviderTurnID != p.turn || last.Phase != s.Phase || last.CanSteer != s.CanSteer ||
		last.CanInterrupt != s.CanInterrupt || last.Reason != s.Reason || last.TerminalStatus != s.TerminalStatus {
		s.Revision = last.Revision + 1
	} else {
		s.Revision = last.Revision
	}
	p.live.last = s
	return s
}

// QualifyLiveControl is called only after the adapter durably binds the exact
// continuation and original usage attempt to the returned native turn.
func (p *Participant) QualifyLiveControl(session seam.ProviderSession) error {
	c := p.broker.owner
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.spec.Kind != "dispatch" || p.live.revoked || p.released || p.closing || p.failure != nil ||
		!p.turnIssued || p.thread != session.ProviderSessionID || p.turn != session.ProviderTurnID || !identifier(p.turn) {
		return failure("live_turn_qualification_refused")
	}
	p.live.qualified = true
	p.snapshotLocked()
	c.signalLocked()
	return nil
}

func (p *Participant) RevokeLiveControl() {
	c := p.broker.owner
	c.mu.Lock()
	p.live.revoked = true
	p.snapshotLocked()
	c.signalLocked()
	c.mu.Unlock()
}

// LiveControlObservation takes a state and change subscription atomically, so
// the adapter's single publication worker cannot miss a native transition.
func (p *Participant) LiveControlObservation() (seam.ProviderLiveState, <-chan struct{}) {
	c := p.broker.owner
	c.mu.Lock()
	defer c.mu.Unlock()
	return p.snapshotLocked(), c.changed
}
