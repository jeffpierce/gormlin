package managedbroker

import (
	"context"
	"os"
)

// Called without the coordinator lock after native event and usage owners drain.
func (b *broker) closeRetention(ctx context.Context) error {
	c := b.owner
	c.mu.Lock()
	b.retentionClosing = true
	for b.retentionReaders > 0 {
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return failure("retention_lookup_drain_timeout")
		}
		c.mu.Lock()
	}
	index := b.retention
	if index == nil {
		err := b.retentionErr
		c.mu.Unlock()
		return err
	}
	if b.latePending != 0 || len(b.retentionPending) > 0 || b.lateErr != nil || b.retentionErr != nil {
		b.record(nil, "retention_cleanup_held", "accounting_or_storage_unsettled")
		err := b.retentionErr
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	index.mu.Lock()
	root := index.root
	index.mu.Unlock()
	if root != "" {
		if err := os.RemoveAll(root); err != nil {
			c.mu.Lock()
			b.record(nil, "retention_cleanup_failed", "retention_directory_remove_failed", "error_type", retentionErrorType(err))
			c.mu.Unlock()
			return failure("retention_directory_remove_failed")
		}
	}
	c.mu.Lock()
	b.retention, b.tombstones, b.usageWriters = nil, nil, nil
	b.record(nil, "retention_index_closed", "none")
	c.mu.Unlock()
	return nil
}
