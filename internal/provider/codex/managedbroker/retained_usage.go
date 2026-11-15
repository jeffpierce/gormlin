package managedbroker

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Observe captures one shared authority, never an attempt observer. The attempt
// ID travels as data and is validated by the original durable usage store.
type UsageRetention struct {
	AttemptID   seam.OpaqueID
	AuthorityID seam.OpaqueID
	Observe     func(context.Context, seam.OpaqueID, managedprocess.Event) error
}
type usageRetentionWriter func(context.Context, seam.OpaqueID, managedprocess.Event) error

func validUsageRetention(value *UsageRetention) bool {
	return value != nil && identifier(string(value.AttemptID)) && identifier(string(value.AuthorityID)) && value.Observe != nil
}

func (p *Participant) retainUsageDescriptorLocked(saved *lateOwner) bool {
	target, b := p.spec.RetainedUsage, p.broker
	if target == nil {
		return true
	} // legacy isolated fixture, not production admission
	if !validUsageRetention(target) {
		b.retentionFailureLocked(errors.New("usage retention identity missing"))
		return false
	}
	row := retainedTurn{Thread: p.thread, Turn: p.turn, Operation: p.spec.OperationID, Trace: p.spec.TraceID,
		Participant: p.id, Authority: target.AuthorityID, Attempt: target.AttemptID}
	if !b.publishRetentionLocked(row, "usage") {
		return false
	}
	if b.usageWriters == nil {
		b.usageWriters = make(map[seam.OpaqueID]usageRetentionWriter)
	}
	if b.usageWriters[target.AuthorityID] == nil {
		b.usageWriters[target.AuthorityID] = target.Observe
	}
	saved.authority = target.AuthorityID
	saved.attempt, saved.writer = target.AttemptID, b.usageWriters[target.AuthorityID]
	saved.observe = nil
	saved.persisted = true
	return true
}

func (b *broker) loadLateOwnerLocked(key turnKey, row *retainedTurn) *lateOwner {
	if b.retentionErr != nil {
		return nil
	}
	if row == nil {
		return nil
	}
	writer := b.usageWriters[row.Authority]
	if writer == nil || !identifier(string(row.Attempt)) {
		b.retentionFailureLocked(errors.New("retained usage authority missing"))
		return nil
	}
	saved := &lateOwner{operation: row.Operation, trace: row.Trace, participant: row.Participant, key: key,
		attempt: row.Attempt, authority: row.Authority, writer: writer, persisted: true, released: true}
	// Pending jobs pin this object. An idle released owner is removed after the
	// job; subsequent events reconstruct it from the same exact durable identity.
	if b.lateOwners == nil {
		b.lateOwners = make(map[turnKey]*lateOwner)
	}
	b.lateOwners[key] = saved
	return saved
}

func (b *broker) releaseLateOwnerLocked(saved *lateOwner) {
	if saved != nil && saved.persisted && saved.released && saved.pending == 0 && b.lateOwners[saved.key] == saved {
		delete(b.lateOwners, saved.key)
	}
}
