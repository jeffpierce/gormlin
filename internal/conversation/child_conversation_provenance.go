package conversation

import (
	"context"
	"log/slog"
	"slices"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Both lists use transcript facts only. Permission and dispatch checks
// continue to use the exact assignment, not this display label.
func (f conversationFacts) spawnedChild() bool {
	if f.SpawnedChild {
		return true
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.bootstraps[f.ConversationID].spawnedChild
}

// recordedConversationPredecessors walks the committed rollover links back
// from the exact active conversation: the conversation first, then each
// predecessor. A link back to a conversation already walked ends the walk.
// The error is always nil; the signature is kept for its callers.
func recordedConversationPredecessors(_ context.Context, active seam.OpaqueID) ([]seam.OpaqueID, error) {
	if active == "" {
		return nil, nil
	}
	// The hub indexes committed successors when it publishes their bootstraps.
	// Walk only this lineage under the lock, including the usual one-chat case.
	hub.mu.Lock()
	defer hub.mu.Unlock()
	chain := []seam.OpaqueID{active}
	for current := active; ; {
		entry := hub.rollovers[hub.bootstraps[current].command]
		if entry == nil || entry.view.Phase != "committed" {
			return chain, nil
		}
		record := entry.view
		next := record.Predecessor.ConversationID
		if slices.Contains(chain, next) {
			noteRolloverOnce(slog.LevelWarn, "predecessor_cycle\x00"+string(active)+"\x00"+string(next), "conversation.context_rollover.chain_returns",
				"conversation_id", active, "ended_at", current, "returns_to", next, "command_id", record.CommandID,
				"effect", "the predecessors walked so far are used; the walk ends where the links return")
			return chain, nil
		}
		chain = append(chain, next)
		current = next
	}
}
