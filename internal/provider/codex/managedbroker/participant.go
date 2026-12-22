package managedbroker

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (p *Participant) Notifications() <-chan managedprocess.Event { return p.events }
func (p *Participant) Done() <-chan struct{}                      { return p.done }
func (p *Participant) UserAgent() string                          { return p.broker.process.UserAgent() }
func (p *Participant) LaunchedFiles() ([]string, error)           { return p.broker.process.LaunchedFiles() }
func (p *Participant) Ended() <-chan struct{}                     { return p.broker.process.Ended() }
func (p *Participant) PID() int                                   { return p.broker.process.PID() }
func (p *Participant) Affinity() seam.NativeHomeAffinity          { return p.broker.key.affinity }
func (p *Participant) ControlsLiveTurn() bool                     { return p.controls }
func (p *Participant) Failure() error {
	p.broker.owner.mu.Lock()
	defer p.broker.owner.mu.Unlock()
	return p.failure
}

// SubscribeRetry observes sampling retries for this participant's bound turn.
func (p *Participant) SubscribeRetry(turnID string) (<-chan appserver.RetryObservation, func()) {
	b := p.broker
	b.owner.mu.Lock()
	defer b.owner.mu.Unlock()
	if turnID == "" || p.turn != turnID || p.closing || p.released {
		return nil, func() {}
	}
	return b.process.SubscribeRetry(turnID)
}

func (p *Participant) failLocked(err error) {
	if p.failure == nil {
		p.failure = err
		p.snapshotLocked()
		p.broker.record(p, "failed", cause(err))
	}
	if !p.doneClosed {
		close(p.done)
		p.doneClosed = true
	}
	// A failed consumer is not required to keep running merely to release its
	// native ownership. Cleanup remains this coordinator's bounded work.
	p.closeOnce.Do(func() { go p.closeParticipant() })
}

func (b *broker) failLocked(err error) {
	if b.err != nil {
		return
	}
	b.err = err
	for p := range b.participants {
		p.failLocked(err)
	}
	b.record(nil, "broker_failed", cause(err))
	b.beginCloseLocked()
	b.owner.signalLocked()
}

// Close is a participant release, not an unconditional process stop. A fenced
// owner remains recorded while a sibling progresses, until terminal or tree proof.
func (p *Participant) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() { go p.closeParticipant() })
	<-p.closeDone
	p.broker.owner.mu.Lock()
	defer p.broker.owner.mu.Unlock()
	return p.closeErr
}

func (p *Participant) closeParticipant() {
	b, c := p.broker, p.broker.owner
	c.mu.Lock()
	p.closing = true
	p.snapshotLocked()
	p.preserveUsageLocked()
	c.signalLocked()
	c.mu.Unlock()
	// An issued start is bounded independently of cancellation. Wait for that
	// call to finish before deciding which exact native effect needs interrupt.
	deadline := time.Now().Add(reconcileTimeout + interruptTimeout + time.Second)
	timer := time.NewTimer(time.Until(deadline))
	select {
	case p.callSlot <- struct{}{}:
		<-p.callSlot
	case <-timer.C:
		c.mu.Lock()
		p.failLocked(failure("request_reconciliation_timeout"))
		if p.thread != "" {
			b.fences[p.thread] = true
		} else {
			b.failLocked(p.failure)
		}
		c.mu.Unlock()
	}
	timer.Stop()
	if controlErr := p.waitControlPins(deadline); controlErr != nil {
		c.mu.Lock()
		p.failLocked(controlErr)
		b.fences[p.thread] = true
		c.mu.Unlock()
	}
	err := p.reconcile()
	c.mu.Lock()
	for cb := range p.callbacks {
		b.rejectLocked(managedprocess.Event{Reply: cb.respond}, "participant_cancelled")
	}
	if p.failure != nil && err == nil {
		err = p.failure
	}
	if p.late != nil && p.late.err != nil && err == nil {
		err = p.late.err
	}
	if p.spec.Kind == "context-compaction" && p.compactionIssued && !p.terminalSeen {
		b.fences[p.thread] = true
		if err == nil {
			err = failure("context_compaction_terminal_unobserved")
		}
	}
	if err != nil && p.thread != "" && !p.terminalSeen {
		// A stale live-stop observer has no authority to fence a successor.
		if _, ownerErr := p.interruptOwnerLocked(); ownerErr == nil {
			b.fences[p.thread] = true
		}
	}
	p.closeErr = err
	p.finishLocked()
	b.closeIfUnusedLocked()
	last := b.closing
	c.signalLocked()
	c.mu.Unlock()
	if last {
		<-b.done
		c.mu.Lock()
		if b.closeErr != nil {
			p.closeErr = b.closeErr
		}
		c.mu.Unlock()
	} else {
		p.waitOwnLateUsage()
	}
	c.mu.Lock()
	if p.late != nil && p.late.err != nil && p.closeErr == nil {
		p.closeErr = p.late.err
	}
	b.record(p, "participant_released", cause(p.closeErr))
	close(p.closeDone)
	c.mu.Unlock()
}

func (p *Participant) reconcile() error {
	b, c := p.broker, p.broker.owner
	c.mu.Lock()
	if p.terminalSeen || (p.spec.Kind != "dispatch" && !p.interruptIssued) || (p.spec.Kind == "dispatch" && !p.turnIssued) {
		c.mu.Unlock()
		return nil
	}
	if p.thread == "" || p.turn == "" {
		c.mu.Unlock()
		return failure("native_effect_identity_unconfirmed")
	}
	if b.closing {
		done := b.done
		c.mu.Unlock()
		<-done
		return failure("native_terminal_unobserved")
	}
	owner, err := p.interruptOwnerLocked()
	if err != nil {
		c.mu.Unlock()
		return err
	}
	op := owner.interruptLocked()
	c.mu.Unlock()
	<-op.done
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.terminalSeen {
		return nil
	}
	return op.err
}
func (p *Participant) finishLocked() {
	if p.released {
		return
	}
	b := p.broker
	p.drainQueuedUsageLocked()
	p.released = true
	if p.late != nil {
		p.late.released = true
		b.releaseLateOwnerLocked(p.late)
	}
	if p.late != nil && p.late.persisted {
		p.spec.ObserveLateUsage, p.spec.RetainedUsage = nil, nil
	}
	p.snapshotLocked()
	if !p.doneClosed {
		close(p.done)
		p.doneClosed = true
	}
	if p.thread != "" && p.turn != "" {
		b.rememberTurnLocked(turnKey{p.thread, p.turn})
		key := threadResourceKey{p.thread, HostMCPServerName}
		if resource, exists := b.threadResources[key]; exists && p.turnIssued && p.terminalSeen && b.threads[p.thread] == p {
			resource.previousTurn = p.turn
			b.threadResources[key] = resource
		}
	}
	if b.threads[p.thread] == p && (!p.turnIssued || p.terminalSeen) && !b.fences[p.thread] {
		delete(b.threads, p.thread)
	}
	// Keep uncertain owners and tombstones until process shutdown. They prevent
	// a late notification from being attributed to a new operation on this thread.
	if !b.fences[p.thread] && len(p.callbacks) == 0 {
		delete(b.participants, p)
	}
}
