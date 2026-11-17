package managedbroker

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const lateUsageCallTimeout = 5 * time.Second
const lateUsageDrainTimeout = 10 * time.Second

// Tombstones retain only the original usage callback and bounded coordinates,
// never a participant, stream sink, credential, or arbitrary transcript body.
type lateOwner struct {
	operation, trace    string
	participant         seam.OpaqueID
	pending             int
	key                 turnKey
	observe             func(context.Context, managedprocess.Event) error
	err                 error
	attempt             seam.OpaqueID
	authority           seam.OpaqueID
	writer              usageRetentionWriter
	persisted, released bool
}
type lateUsage struct {
	owner *lateOwner
	event managedprocess.Event
}

func (b *broker) startLateUsageLocked() {
	b.lateOwners = make(map[turnKey]*lateOwner)
	b.lateQueue = make(chan lateUsage, 128)
	b.lateDone = make(chan struct{})
	b.eventsDone = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	b.lateCancel = cancel
	go b.lateUsageLoop(ctx)
}

func (p *Participant) preserveUsageLocked() {
	if p.spec.Kind != "dispatch" || !p.turnIssued || p.thread == "" || p.turn == "" {
		return
	}
	b := p.broker
	if p.late != nil {
		return
	}
	if b.lateOwners == nil {
		b.lateOwners = make(map[turnKey]*lateOwner)
	}
	key := turnKey{p.thread, p.turn}
	if previous := b.lateOwners[key]; previous != nil {
		p.late = previous
		return
	}
	p.late = &lateOwner{operation: p.spec.OperationID, trace: p.spec.TraceID, participant: p.id, key: key, observe: p.spec.ObserveLateUsage}
	if !p.retainUsageDescriptorLocked(p.late) {
		return
	}
	p.late.released = p.released
	b.lateOwners[key] = p.late
	if p.released && p.late.persisted {
		p.spec.ObserveLateUsage, p.spec.RetainedUsage = nil, nil
		b.releaseLateOwnerLocked(p.late)
	}
}

func (b *broker) routeLateUsageLocked(event managedprocess.Event, ids eventIdentity, stored ...*retainedTurn) bool {
	if event.Request || event.Method != appserver.NotifTokenUsage {
		return false
	}
	saved := b.lateOwners[turnKey{ids.ThreadID, ids.TurnID}]
	if saved == nil && len(stored) > 0 && stored[0] != nil {
		saved = b.loadLateOwnerLocked(turnKey{ids.ThreadID, ids.TurnID}, stored[0])
	}
	if saved == nil {
		return b.retentionErr != nil
	}
	b.enqueueLateUsageLocked(saved, event)
	b.releaseLateOwnerLocked(saved)
	return true
}

func (b *broker) enqueueLateUsageLocked(saved *lateOwner, event managedprocess.Event) {
	if saved.observe == nil && saved.writer == nil {
		b.lateFailureLocked(saved, "late_usage_observer_missing")
		return
	}
	if b.lateSealed {
		b.lateFailureLocked(saved, "late_usage_after_drain")
		return
	}
	if b.latePending >= 128 || len(event.Params) > appserver.MaxFrameBytes {
		b.lateFailureLocked(saved, "late_usage_queue_overflow")
		return
	}
	copyEvent, ok := event.Clone()
	if !ok {
		b.lateFailureLocked(saved, "event_lease_released")
		return
	}
	select {
	case b.lateQueue <- lateUsage{saved, copyEvent}:
		b.latePending++
		saved.pending++
		b.lateRecord(saved, "late_usage_queued", "none")
	default:
		copyEvent.Release()
		b.lateFailureLocked(saved, "late_usage_queue_overflow")
	}
}

func (b *broker) lateUsageLoop(ctx context.Context) {
	defer close(b.lateDone)
	for job := range b.lateQueue {
		callCtx, cancel := context.WithTimeout(ctx, lateUsageCallTimeout)
		err := observeLateUsage(callCtx, job)
		job.event.Release()
		timedOut := callCtx.Err() != nil
		cancel()
		b.owner.mu.Lock()
		b.latePending--
		job.owner.pending--
		if timedOut {
			b.lateFailureLocked(job.owner, "late_usage_observer_timeout")
		} else if err != nil {
			b.lateFailureLocked(job.owner, "late_usage_observer_failed")
		} else {
			b.lateRecord(job.owner, "late_usage_persisted", "none")
		}
		b.releaseLateOwnerLocked(job.owner)
		b.owner.signalLocked()
		b.owner.mu.Unlock()
	}
}

func observeLateUsage(ctx context.Context, job lateUsage) (err error) {
	defer func() {
		if recover() != nil {
			err = failure("late_usage_observer_panicked")
		}
	}()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if job.owner.writer != nil {
		return job.owner.writer(ctx, job.owner.attempt, job.event)
	}
	return job.owner.observe(ctx, job.event)
}

func (b *broker) lateFailureLocked(saved *lateOwner, cause string) {
	err := failure(cause)
	if saved != nil && saved.err == nil {
		saved.err = err
	}
	if b.lateErr == nil {
		b.lateErr = err
	}
	b.lateRecord(saved, "late_usage_unsettled", cause)
	b.owner.signalLocked()
}

func (b *broker) lateRecord(saved *lateOwner, state, cause string) {
	attrs := []any{"module", "provider.codex.broker", "receipt", true, "home_id", b.key.affinity.HomeID, "route_id", b.key.route.id, "route_generation", b.key.route.generation, "state", state, "cause_type", cause, "queue_depth", b.latePending, "queue_bound", 128}
	if b.process != nil {
		attrs = append(attrs, "pid", b.process.PID())
	}
	if saved != nil {
		attrs = append(attrs, "participant_id", saved.participant, "operation_id", saved.operation, "trace_id", saved.trace, "thread_id", saved.key.thread, "turn_id", saved.key.turn)
	}
	if state == "late_usage_unsettled" {
		b.owner.log.Warn("managed Codex late usage", append(attrs, "effect", "usage for a settled turn not recorded")...)
	} else {
		b.owner.log.Info("managed Codex late usage", attrs...)
	}
}

// Called outside the ownership lock. The reader remains alive during the first
// drain; after native shutdown the final drain seals the queue and its owner.
func (b *broker) drainLateUsage(final bool) {
	ctx, cancel := context.WithTimeout(context.Background(), lateUsageDrainTimeout)
	defer cancel()
	c := b.owner
	c.mu.Lock()
	if final && !b.lateSealed {
		b.lateSealed = true
		close(b.lateQueue)
	}
	for b.latePending > 0 {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			c.mu.Lock()
			for _, saved := range b.lateOwners {
				if saved.pending > 0 {
					b.lateFailureLocked(saved, "late_usage_drain_timeout")
				}
			}
			b.lateFailureLocked(nil, "late_usage_drain_timeout")
			b.lateCancel()
			c.mu.Unlock()
			return
		}
		c.mu.Lock()
	}
	c.mu.Unlock()
	if final {
		b.lateCancel()
		select {
		case <-b.lateDone:
		case <-ctx.Done():
			c.mu.Lock()
			b.lateFailureLocked(nil, "late_usage_worker_exit_unobserved")
			c.mu.Unlock()
		}
	}
}

func (p *Participant) drainQueuedUsageLocked() {
	p.preserveUsageLocked()
	for {
		select {
		case event := <-p.events:
			if p.late != nil && !event.Request && event.Method == appserver.NotifTokenUsage {
				p.broker.enqueueLateUsageLocked(p.late, event)
			}
			event.Release()
		default:
			p.releaseBacklogLocked()
			return
		}
	}
}

// A sibling may keep the process alive; this release still waits for accounting
// already accepted for its original attempt, without draining the sibling.
func (p *Participant) waitOwnLateUsage() {
	b, c := p.broker, p.broker.owner
	ctx, cancel := context.WithTimeout(context.Background(), lateUsageDrainTimeout)
	defer cancel()
	c.mu.Lock()
	for p.late != nil && p.late.pending > 0 {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			c.mu.Lock()
			b.lateFailureLocked(p.late, "participant_accounting_drain_timeout")
			c.mu.Unlock()
			return
		}
		c.mu.Lock()
	}
	c.mu.Unlock()
}
