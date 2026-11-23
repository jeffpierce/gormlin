package conversation

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// evictOldestUncertainLocked frees one slot when the registry is at its bound:
// it drops the oldest claim that is only being kept (uncertain), never one whose
// command is still running. When every entry is running it evicts nothing and
// the new command is admitted anyway; a full table never refuses a send.
// pendingCommands is held.
func evictOldestUncertainLocked() (*commandClaim, int) {
	n := len(pendingCommands.entries)
	if n < maxPendingCommands {
		return nil, n
	}
	var oldest *commandClaim
	for _, claim := range pendingCommands.entries {
		if claim.uncertain && (oldest == nil || claim.created.Before(oldest.created)) {
			oldest = claim
		}
	}
	if oldest != nil {
		delete(pendingCommands.entries, oldest.id)
	}
	return oldest, n
}

func (c *commandClaim) finish(completed bool) {
	if c == nil {
		return
	}
	// A command whose decision record is still being retained is the one case
	// that keeps its claim: that retry resumes it (reconcilePendingDecision).
	// Every other outcome is known here. A dispatch that was admitted has its
	// intent as owner, so a resend of the same id is refused as already sent; a
	// send refused before admission sent nothing, so its id is free again.
	keep := !completed && hasPendingWorkDecision(c.id)
	pendingCommands.Lock()
	if pendingCommands.entries[c.id] != c {
		pendingCommands.Unlock()
		return
	}
	effects, operation := c.effects, c.operation
	if !completed && effects && keep {
		c.uncertain = true
		pendingCommands.Unlock()
		return
	}
	delete(pendingCommands.entries, c.id)
	pendingCommands.Unlock()
	if !completed && effects {
		slog.Default().Info("conversation.command.claim_released", "module", string(seam.ModuleConversation), "decision_point", "command_reservation",
			"command_id", c.id, "owner", c.kind, "operation_id", operation, "owner_recorded", len(existingCommandOwners(c.id)) != 0,
			"effect", "the command ended without a result; a resend of this id is refused only if an owner record exists, otherwise it is sent as new")
	}
}

func hasPendingWorkDecision(id seam.OpaqueID) bool {
	work.mu.Lock()
	defer work.mu.Unlock()
	return work.pendingDecisions[id] != nil
}
