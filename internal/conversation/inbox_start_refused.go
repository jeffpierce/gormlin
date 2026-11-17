package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RefusedBeforeAdmission clears the marks a send places before it selects a
// route, when the journal refused the batch before entering its admission.
// It succeeds only while every item is still pending, unclaimed and owned by
// this hold: nothing was written or sent, so the batch is released like any
// send refused before its effect, and the next gathering takes it again.
func (h *inboxStartHold) RefusedBeforeAdmission(operation seam.OpaqueID) error {
	if h == nil || h.store == nil || operation == "" {
		return inboxStartPending()
	}
	ctx, flush := stateNotificationScope(context.Background())
	defer flush()
	f := h.store.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inboxStartHolds[h.conversation] != h || h.entered || h.transferred || (h.operation != "" && h.operation != operation) {
		return inboxStartPending()
	}
	for _, id := range h.items {
		r := f.inbox[id]
		if r == nil || r.start != h || r.item.State != seam.InboxStatePending || r.claim != nil {
			return inboxStartPending()
		}
	}
	changed := h.possible || h.uncertain || h.recoveryUnavailable
	h.possible, h.uncertain, h.recoveryUnavailable = false, false, false
	if changed {
		notifyStateContext(ctx, seam.StateTopicConversationInbox, string(h.conversation), 0)
	}
	return nil
}

// RefusedBeforeAdmission forgets the possible effect recorded for a command
// whose admission the journal refused before entering it. The command then
// ends as any refused command does instead of staying held for reconciliation.
func (c *commandClaim) RefusedBeforeAdmission(operation seam.OpaqueID) error {
	if c == nil || operation == "" {
		return journalError(seam.CodeProtocolUnqualified, "command_operation_missing", "The original command operation is unavailable.")
	}
	pendingCommands.Lock()
	defer pendingCommands.Unlock()
	if pendingCommands.entries[c.id] != c || c.operation != operation || c.committed {
		return journalError(seam.CodeConversationActionConflict, "command_operation_changed", "The command belongs to a different operation.")
	}
	c.effects, c.uncertain = false, false
	return nil
}
