package conversation

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// dropDiscordMemory removes every Discord route, source, cursor, projection and
// delivery that points at id, so a reply to an old message cannot resolve to a
// conversation that has no transcript file. It returns how many it removed.
func dropDiscordMemory(id seam.OpaqueID) int {
	d := discordState
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for k := range d.cursors {
		if k.conversation == id {
			delete(d.cursors, k)
			n++
		}
	}
	for k := range d.projections {
		if k.conversation == id {
			delete(d.projections, k)
			n++
		}
	}
	for k, r := range d.deliveries {
		if r.delivery.ConversationID == id {
			delete(d.deliveries, k)
			n++
		}
	}
	for k, r := range d.threads {
		if r.conversation == id {
			delete(d.threads, k)
			n++
		}
	}
	for k, r := range d.messages {
		if r.conversation == id {
			delete(d.messages, k)
			n++
		}
	}
	for k, s := range d.sources {
		if s.conversation == id {
			delete(d.sources, k)
			n++
		}
	}
	return n
}

// dropFlightMemory removes the inbox items, recovery events and grants held for
// id. A running turn is refused before this runs, so live controls, wakes and
// provider attempts are already finished. It returns how many it removed and
// the inbox items among them.
func dropFlightMemory(id seam.OpaqueID) (int, []seam.InboxItem) {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	var items []seam.InboxItem
	for k, r := range f.inbox {
		if r.item.ConversationID == id {
			items = append(items, r.item)
			if meta := r.item.AgentMessage; meta != nil && r.item.State == seam.InboxStatePending {
				slog.Warn("conversation.inbox.agent_message_refused", "module", "conversation", "receipt", true,
					"conversation_id", id, "item_id", k, "sender_id", meta.SenderID, "target_id", meta.TargetID, "cause", "agent_main_conversation_removed")
			}
			if hold := r.item.DAGHold; hold != nil && r.item.State == seam.InboxStatePending {
				dagHoldLog(slog.Default(), *hold, id, k).Warn("DAG hold inbox refused", "cause", "main_conversation_removed")
			}
			delete(f.inbox, k)
			n++
		}
	}
	for k, g := range f.grants {
		if g.conversation == id {
			delete(f.grants, k)
			n++
		}
	}
	kept := f.events[:0]
	for _, e := range f.events {
		if e.Conversation == id {
			n++
			continue
		}
		kept = append(kept, e)
	}
	f.events = kept
	return n, items
}
