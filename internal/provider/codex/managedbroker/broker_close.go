package managedbroker

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (b *broker) beginCloseLocked() {
	if b.closing {
		return
	}
	b.closing = true
	if b.opening {
		b.startupCancel()
		return
	}
	for p := range b.participants {
		p.preserveUsageLocked()
	}
	resources := b.detachThreadResourcesLocked()
	go func() {
		resourceErr := closeThreadResources(resources)
		// Share the existing pre-drain/process-close phase budget; pin drainage
		// must not add another full reconciliation phase to host shutdown.
		pinDeadline := time.Now().Add(reconcileTimeout)
		b.drainLateUsage(false)
		var processErr error
		if b.process != nil {
			processErr = b.process.Close()
		}
		err := errors.Join(resourceErr, processErr)
		<-b.eventsDone
		c := b.owner
		c.mu.Lock()
		b.discardEarlyLocked()
		var participants []*Participant
		for p := range b.participants {
			participants = append(participants, p)
		}
		c.mu.Unlock()
		for _, p := range participants {
			err = errors.Join(err, p.waitControlPins(pinDeadline))
		}
		c.mu.Lock()
		// The process/reader can no longer add participant events. Drain every
		// accepted participant queue before sealing the accounting worker.
		for p := range b.participants {
			for cb := range p.callbacks {
				cb.releaseLocked()
			}
			if p.failure == nil && !p.terminalSeen && p.turnIssued {
				p.failure = failure("process_closed_without_terminal")
			}
			if !p.released {
				p.finishLocked()
			}
		}
		c.mu.Unlock()
		b.drainLateUsage(true)
		publicationCtx, publicationCancel := context.WithTimeout(context.Background(), reconcileTimeout)
		publicationErr := b.waitRetention(publicationCtx)
		var retentionErr error
		if err == nil && publicationErr == nil {
			retentionErr = b.closeRetention(publicationCtx)
		}
		publicationCancel()
		c.mu.Lock()
		b.closeErr = errors.Join(err, b.lateErr, retentionErr, publicationErr)
		if b.closeErr == nil {
			delete(c.brokers, b.key)
		}
		b.record(nil, "closed", cause(b.closeErr))
		close(b.done)
		c.signalLocked()
		c.mu.Unlock()
	}()
}

func cause(err error) string {
	if err == nil {
		return "none"
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && (typed.UnderlyingCause.Source == "provider.codex.broker" || typed.UnderlyingCause.Source == "provider.codex.managed") &&
		identifier(typed.UnderlyingCause.Type) {
		return typed.UnderlyingCause.Type
	}
	return "ownership_unconfirmed"
}
