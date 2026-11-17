package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Abandon drops the hold of a send the person stopped before its admission
// was confirmed. The stopped operation is no longer an owner in this host, so
// its batch is handed to the ordinary inbox recovery, which settles whatever
// the admission wrote exactly as it does for an owner that is gone.
func (h *inboxStartHold) Abandon(operation seam.OpaqueID) error {
	if h == nil || h.store == nil {
		return inboxStartPending()
	}
	ctx, flush := stateNotificationScope(context.Background())
	defer flush()
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || (h.operation != "" && h.operation != operation) {
		return inboxStartPending()
	}
	for _, id := range h.items {
		if r := f.inbox[id]; r != nil && r.start == h {
			r.start = nil
		}
	}
	delete(f.inboxStartHolds, h.conversation)
	notifyStateContext(ctx, seam.StateTopicConversationInbox, string(h.conversation), 0)
	notifyStateContext(ctx, seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
	return nil
}

// Abandon forgets the reservation of a command whose operation the person
// stopped. Each gathering of a queued batch uses a new command, so nothing
// retries this one.
func (c *commandClaim) Abandon() {
	if c == nil {
		return
	}
	pendingCommands.Lock()
	if pendingCommands.entries[c.id] == c {
		delete(pendingCommands.entries, c.id)
	}
	pendingCommands.Unlock()
}
