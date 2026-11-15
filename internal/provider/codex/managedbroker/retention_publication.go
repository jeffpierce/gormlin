package managedbroker

import (
	"context"
	"errors"
	"os"
)

type retentionKey struct {
	turnKey
	kind string
}
type retentionPublication struct {
	row  retainedTurn
	done chan struct{}
	err  error
}

// Admission waits for publication without occupying the shared ownership lock.
// Existing participants and their Stop paths remain live. There is no lifetime
// turn ceiling: storage latency applies temporary admission backpressure.
func (b *broker) waitRetention(ctx context.Context) error {
	for {
		b.owner.mu.Lock()
		if b.retentionErr != nil {
			err := b.retentionErr
			b.owner.mu.Unlock()
			return err
		}
		var done <-chan struct{}
		for _, pending := range b.retentionPending {
			done = pending.done
			break
		}
		b.owner.mu.Unlock()
		if done == nil {
			return nil
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (b *broker) publishRetentionLocked(row retainedTurn, kind string) bool {
	if b.retentionClosing {
		b.retentionFailureLocked(errors.New("retention closed before identity publication"))
		return false
	}
	if b.retentionErr != nil {
		return false
	}
	key := retentionKey{turnKey{row.Thread, row.Turn}, kind}
	if old := b.retentionPending[key]; old != nil {
		if old.row != row {
			b.retentionFailureLocked(errors.New("retained identity conflict"))
			return false
		}
		return true
	}
	if b.retention == nil {
		b.retention = &retentionIndex{}
	}
	if b.retentionPending == nil {
		b.retentionPending = make(map[retentionKey]*retentionPublication)
	}
	job := &retentionPublication{row: row, done: make(chan struct{})}
	b.retentionPending[key] = job
	b.retentionVersion++
	index := b.retention
	go func() {
		err := index.put(row, kind)
		b.owner.mu.Lock()
		job.err = err
		if err != nil {
			b.retentionFailureLocked(err)
		} else {
			delete(b.retentionPending, key)
		}
		close(job.done)
		b.owner.signalLocked()
		b.owner.mu.Unlock()
	}()
	return true
}

func (b *broker) retentionFailureLocked(err error) {
	if err == nil || b.retentionErr != nil {
		return
	}
	b.retentionErr = failure("retained_identity_storage_failed")
	b.record(nil, "retention_failed", "retained_identity_storage_failed", "error_type", retentionErrorType(err))
	b.lateFailureLocked(nil, "retained_identity_storage_failed")
	b.failLocked(b.retentionErr)
}

func retentionErrorType(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, os.ErrExist):
		return "existing_identity"
	default:
		return "storage_or_identity"
	}
}

func (b *broker) rememberTurnLocked(key turnKey) bool {
	if !identifier(key.thread) || !identifier(key.turn) {
		return false
	}
	if b.tombstones[key] {
		return true
	}
	if !b.publishRetentionLocked(retainedTurn{Thread: key.thread, Turn: key.turn}, "closed") {
		return false
	}
	if b.tombstones == nil {
		b.tombstones = make(map[turnKey]bool)
	}
	if len(b.tombstones) >= retainedIdentityCache {
		for old := range b.tombstones {
			delete(b.tombstones, old)
			break
		}
	}
	b.tombstones[key] = true
	return true
}

func (b *broker) pendingTurnLocked(key turnKey) bool {
	return b.tombstones[key] || b.retentionPending[retentionKey{key, "closed"}] != nil
}

// Only an exact live Stop bypasses admission pressure. Recovery/compaction and
// ownerless Stop can create new identities and share the same bounded admission.
func (b *broker) retentionAdmissionWaitLocked(s Spec) bool {
	if len(b.retentionPending) == 0 || b.retentionErr != nil || b.closing {
		return false
	}
	owner := b.threads[s.ThreadID]
	liveStop := s.Kind == "stop" && owner != nil && owner.spec.OperationID == s.OperationID && owner.turn == s.TurnID && owner.turnIssued && !owner.terminalSeen && !owner.released
	return !liveStop
}
