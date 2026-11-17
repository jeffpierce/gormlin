package managedbroker

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (c *Coordinator) Acquire(ctx context.Context, s Spec) (*Participant, error) {
	if c == nil || ctx == nil || ctx.Err() != nil {
		return nil, failure("acquire_context_invalid")
	}
	launcher, err := c.launcherFor(s)
	if err != nil {
		return nil, err
	}
	key, err := c.validate(s, launcher)
	if err != nil {
		return nil, err
	}
	for {
		c.mu.Lock()
		if c.closed || ((s.Kind == "dispatch" || s.Kind == "model-discovery" || s.Kind == "context-compaction") && c.retired[key.route]) {
			c.mu.Unlock()
			return nil, failure("admission_retired")
		}
		b := c.brokers[key]
		if b != nil && b.retentionAdmissionWaitLocked(s) {
			c.mu.Unlock()
			if err := b.waitRetention(ctx); err != nil {
				return nil, err
			}
			continue
		}
		if b != nil {
			if err := s.Home.CheckStoragePeer(b.spec.Home); err != nil {
				c.mu.Unlock()
				return nil, err
			}
		}
		if b != nil && b.closing {
			done := b.done
			c.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
			}
			c.mu.Lock()
			held := b.closeErr
			c.mu.Unlock()
			if held != nil {
				return nil, held
			}
			launcher, err = c.launcherFor(s)
			if err != nil {
				return nil, err
			}
			key, err = c.validate(s, launcher)
			if err != nil {
				return nil, err
			}
			continue
		}
		if b == nil {
			processSpec := s
			processSpec.ObserveLateUsage, processSpec.RetainedUsage = nil, nil
			b = &broker{owner: c, launcher: launcher, key: key, spec: processSpec, ready: make(chan struct{}), done: make(chan struct{}), opening: true,
				participants: make(map[*Participant]bool), threads: make(map[string]*Participant), fences: make(map[string]bool),
				tombstones: make(map[turnKey]bool), pendingTurns: make(map[string]*Participant), rejections: make(chan rejection, 128)}
			c.brokers[key] = b
			startup, cancel := context.WithTimeout(context.Background(), reconcileTimeout)
			b.startupCancel = cancel
			c.closeIdlePeersLocked(b)
			go b.open(startup)
		}
		if b.waiters+len(b.participants) >= maxParticipants {
			c.mu.Unlock()
			return nil, failure("participant_limit")
		}
		b.waiters++
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			c.mu.Lock()
			b.waiters--
			b.closeIfUnusedLocked()
			c.signalLocked()
			c.mu.Unlock()
			return nil, ctx.Err()
		case <-b.ready:
		}
		c.mu.Lock()
		b.waiters--
		if ctx.Err() != nil || b.err != nil || b.closing || c.closed || ((s.Kind == "dispatch" || s.Kind == "model-discovery" || s.Kind == "context-compaction") && c.retired[key.route]) {
			err := b.err
			if err == nil {
				err = failure("admission_cancelled_or_retired")
			}
			b.closeIfUnusedLocked()
			c.signalLocked()
			c.mu.Unlock()
			return nil, err
		}
		p, err := b.attachLocked(s)
		if err != nil {
			b.closeIfUnusedLocked()
		}
		c.signalLocked()
		c.mu.Unlock()
		return p, err
	}
}

func (b *broker) open(ctx context.Context) {
	process, err := b.launcher.OpenShared(managedprocess.WithDispatchIdentity(ctx, b.spec.OperationID, b.spec.TraceID), b.spec.Home, b.spec.Admission, b.spec.Kind)
	b.startupCancel()
	c := b.owner
	c.mu.Lock()
	b.opening, b.process, b.err = false, process, err
	close(b.ready)
	if err != nil {
		b.closing = true
		var typed seam.TypedError
		if errors.As(err, &typed) && (typed.UnderlyingCause.Type == "process_cleanup_unconfirmed" || typed.UnderlyingCause.Type == "home_release_failed" || typed.UnderlyingCause.Type == "dispatch_home_cleanup_held") {
			b.closeErr = err
		}
		resources := b.detachThreadResourcesLocked()
		b.record(nil, "startup_failed", cause(err), startupErrorAttrs(err)...)
		c.mu.Unlock()
		resourceErr := closeThreadResources(resources)
		c.mu.Lock()
		b.closeErr = errors.Join(b.closeErr, resourceErr)
		close(b.done)
		if b.closeErr == nil {
			delete(c.brokers, b.key)
		}
		c.signalLocked()
		c.mu.Unlock()
		return
	} else {
		b.startLateUsageLocked()
		b.eventRouter = newEventRouter(b)
		go b.writeRejections()
		go b.readEvents()
		if b.closing {
			b.closing = false
			b.beginCloseLocked()
		} else {
			b.closeIfUnusedLocked()
		}
	}
	c.signalLocked()
	c.mu.Unlock()
}

func (b *broker) attachLocked(s Spec) (*Participant, error) {
	if len(b.participants) >= maxParticipants {
		return nil, failure("participant_limit")
	}
	reserved := 0
	for p := range b.participants {
		if p.spec.Kind == "dispatch" && len(p.callbacks) == 0 {
			reserved++
		}
	}
	if s.Kind == "dispatch" && b.callbacks+reserved >= maxParticipants {
		return nil, failure("callback_reservation_unavailable")
	}
	p := &Participant{broker: b, spec: s, id: seam.NewOpaqueID(), events: make(chan managedprocess.Event, 128), done: make(chan struct{}),
		terminal: make(chan struct{}), closeDone: make(chan struct{}), callSlot: make(chan struct{}, 1), callbacks: make(map[*callback]bool), thread: s.ThreadID, turn: s.TurnID}
	if s.ThreadID != "" {
		owner := b.threads[s.ThreadID]
		if s.Kind == "dispatch" {
			if owner != nil || b.fences[s.ThreadID] {
				return nil, failure("thread_owned_or_fenced")
			}
			b.threads[s.ThreadID] = p
		} else if s.Kind == "context-compaction" {
			if owner != nil || b.fences[s.ThreadID] {
				return nil, failure("context_compaction_thread_owned_or_fenced")
			}
			b.threads[s.ThreadID] = p
		} else if owner != nil && s.Kind == "stop" {
			if owner.spec.OperationID != s.OperationID || owner.turn != s.TurnID || !owner.turnIssued || owner.terminalSeen || owner.released {
				return nil, failure("live_stop_identity_mismatch")
			}
			p.controls = true
		}
	}
	b.participants[p] = true
	reused := b.idleKept
	b.idleKept = false
	if s.Kind == "dispatch" {
		b.servedDispatch = true
	}
	b.record(p, "admitted", "none", "process_reused", reused)
	return p, nil
}

// closeIfUnusedLocked ends the process once nothing uses it, unless it stays
// for the home's next turn (idle.go).
func (b *broker) closeIfUnusedLocked() {
	if b.waiters != 0 || b.closing {
		return
	}
	for p := range b.participants {
		if !p.released {
			return
		}
	}
	if b.opening {
		b.startupCancel()
		return
	}
	if b.keepIdleLocked() {
		if !b.idleKept {
			b.idleKept = true
			b.record(nil, "idle_kept", "none", "effect", "the Codex process stays for this home's next turn")
		}
		return
	}
	b.beginCloseLocked()
}
