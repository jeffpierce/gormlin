package conversation

import (
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goneDiscordConversations remembers conversations deleted in this process:
// a delayed fact replay must not recreate a route the person deleted, and a
// late outcome retry must not write a new fact file for it. The id is the
// stable logical conversation id; the app never reuses one.
var goneDiscordConversations sync.Map

// Draining and removing use the same lock. A drained batch cannot add its
// last route after a delete has removed the other ones.
var discordReplayMu sync.Mutex

func markDiscordConversationGone(conversationID string) {
	goneDiscordConversations.Store(conversationID, struct{}{})
}

func discordConversationGone(conversationID string) bool {
	_, gone := goneDiscordConversations.Load(conversationID)
	return gone
}

// queueDiscordFactLines hands fact lines to the next
// registerLoadedDiscordRoutes call, in this order.
func queueDiscordFactLines(conversation seam.OpaqueID, lines []discordFactLine) {
	if len(lines) == 0 {
		return
	}
	pending := make([]discordLoadedFact, 0, len(lines))
	for _, line := range lines {
		pending = append(pending, discordLoadedFact{conversation: conversation, fact: line.Fact, at: line.At, value: line.Value})
	}
	discordLoadedFacts.mu.Lock()
	discordLoadedFacts.pending = append(discordLoadedFacts.pending, pending...)
	discordLoadedFacts.mu.Unlock()
}

func discardQueuedDiscordFacts(conversation seam.OpaqueID) {
	discordLoadedFacts.mu.Lock()
	kept := make([]discordLoadedFact, 0, len(discordLoadedFacts.pending))
	for _, fact := range discordLoadedFacts.pending {
		if fact.conversation != conversation {
			kept = append(kept, fact)
		}
	}
	discordLoadedFacts.pending = kept
	discordLoadedFacts.mu.Unlock()
}

// forgetDiscordConversationFacts drops the routing and history rows of a
// deleted conversation, the same rows a restart without its files would have.
// It must run after the transcript locks are released (removeTranscriptFiles
// defers it), because a Discord append may take the transcript lock.
func forgetDiscordConversationFacts(conversationID string) {
	discordReplayMu.Lock()
	defer discordReplayMu.Unlock()
	conversation := seam.OpaqueID(conversationID)
	discardQueuedDiscordFacts(conversation)
	st := discordState
	st.mu.Lock()
	removed := 0
	for key, route := range st.messages {
		if route.conversation == conversation {
			delete(st.messages, key)
			removed++
		}
	}
	for key, route := range st.threads {
		if route.conversation == conversation {
			delete(st.threads, key)
			removed++
		}
	}
	for key, source := range st.sources {
		if source.conversation == conversation {
			delete(st.sources, key)
			removed++
		}
	}
	for key, record := range st.deliveries {
		if record != nil && record.delivery.ConversationID == conversation {
			delete(st.deliveries, key)
			removed++
		}
	}
	for key := range st.cursors {
		if key.conversation == conversation {
			delete(st.cursors, key)
		}
	}
	for key := range st.projections {
		if key.conversation == conversation {
			delete(st.projections, key)
		}
	}
	st.mu.Unlock()
	if removed != 0 {
		slog.Default().Info("discord routes removed with conversation", "module", "discord",
			"conversation_id", conversationID, "rows", removed)
	}
}
