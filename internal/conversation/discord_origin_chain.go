package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// rolloverChain is id and the conversations rollovers continued it in, in
// order, as the inbox pump follows them (message/context_inbox.go). A message
// still waiting at a rollover moves to the successor (movePendingInbox, or
// the boot restore), so the turn that answers it is admitted there.
func (s *Store) rolloverChain(ctx context.Context, id seam.OpaqueID) []seam.OpaqueID {
	chain := []seam.OpaqueID{id}
	seen := map[seam.OpaqueID]bool{id: true}
	for {
		rollover, err := s.ReadContextSuccessor(ctx, id)
		if err != nil || rollover.Phase != "committed" || rollover.Successor == nil || rollover.Successor.ConversationID == "" || seen[rollover.Successor.ConversationID] {
			return chain
		}
		id = rollover.Successor.ConversationID
		seen[id] = true
		chain = append(chain, id)
	}
}

// rolloverTarget is the conversation a pending item of id is delivered in:
// the end of its rollover chain.
func (s *Store) rolloverTarget(ctx context.Context, id seam.OpaqueID) seam.OpaqueID {
	chain := s.rolloverChain(ctx, id)
	return chain[len(chain)-1]
}

// discordOriginFollowed is source moved to the rollover successor whose
// accepted frames name its item, when the conversation it was queued in has
// none: its message was moved there before a turn took it. ok is false when
// no conversation of the chain has the operation.
func (s *Store) discordOriginFollowed(ctx context.Context, source discordSource) (discordSource, seam.OpaqueID, int64, bool) {
	for _, next := range s.rolloverChain(ctx, source.conversation)[1:] {
		moved := source
		moved.conversation = next
		if operation, start := discordOriginOperation(moved); operation != "" {
			s.log.Info("conversation.discord.origin_followed_rollover", "module", "conversation", "item_id", source.item,
				"from_conversation_id", source.conversation, "to_conversation_id", next, "operation_id", operation,
				"cause", "message_moved_to_rollover_successor", "effect", "the reply is read from the successor that answered it")
			return moved, operation, start, true
		}
	}
	return source, "", 0, false
}
