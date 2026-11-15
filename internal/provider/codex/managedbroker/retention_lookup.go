package managedbroker

import "context"

type retentionSnapshot struct {
	version uint64
	closed  bool
	usage   *retainedTurn
}

// Called without Coordinator.mu. Immutable disk identity is looked up on the
// requesting thread's owner, never the sole process reader. Before applying a
// snapshot its version is checked under the ownership lock.
func (b *broker) lookupRetention(ctx context.Context, key turnKey) (retentionSnapshot, error) {
	b.owner.mu.Lock()
	if b.retentionClosing {
		b.owner.mu.Unlock()
		return retentionSnapshot{}, failure("retention_index_closed")
	}
	b.retentionReaders++
	defer func() { b.owner.mu.Lock(); b.retentionReaders--; b.owner.signalLocked(); b.owner.mu.Unlock() }()
	snapshot := retentionSnapshot{version: b.retentionVersion, closed: b.pendingTurnLocked(key)}
	index, err := b.retention, b.retentionErr
	if pending := b.retentionPending[retentionKey{key, "usage"}]; pending != nil {
		row := pending.row
		snapshot.usage = &row
	}
	active := b.threads[key.thread]
	current := active != nil && active.turn == key.turn && !active.released
	knownUsage := false
	if saved := b.lateOwners[key]; saved != nil {
		knownUsage = true
		if saved.persisted {
			row := retainedTurn{Thread: key.thread, Turn: key.turn, Operation: saved.operation, Trace: saved.trace, Participant: saved.participant, Attempt: saved.attempt, Authority: saved.authority}
			snapshot.usage = &row
		}
	}
	b.owner.mu.Unlock()
	if err != nil {
		return snapshot, err
	}
	if ctx.Err() != nil {
		return snapshot, ctx.Err()
	}
	if !identifier(key.thread) || !identifier(key.turn) || current {
		return snapshot, nil
	}
	if !snapshot.closed {
		row, err := index.read(key, "closed")
		if err != nil {
			return snapshot, err
		}
		snapshot.closed = row != nil
	}
	if snapshot.usage == nil && !knownUsage {
		row, err := index.read(key, "usage")
		if err != nil {
			return snapshot, err
		}
		snapshot.usage = row
	}
	return snapshot, nil
}

// Every return holds Coordinator.mu, including errors; callers must unlock.
func (b *broker) lookupCurrentRetention(ctx context.Context, key turnKey) (retentionSnapshot, error) {
	for {
		value, err := b.lookupRetention(ctx, key)
		b.owner.mu.Lock()
		if err != nil {
			if ctx.Err() == nil {
				b.retentionFailureLocked(err)
			}
			return value, err
		}
		if value.version == b.retentionVersion {
			return value, nil
		}
		b.owner.mu.Unlock()
	}
}
