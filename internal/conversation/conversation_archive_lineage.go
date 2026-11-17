package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveWorkLineage is the conversation the person picked followed by each
// predecessor the committed rollover links the host holds lead back to: a
// successor can receive work started by any predecessor, including an
// archived one. It contains only conversations a recorded link names, so the
// walk ends where no link continues into a conversation, where a predecessor's
// transcript cannot be found, or where the links return to a conversation
// already walked; archive and delete then cover fewer conversations, never
// more. The error is the caller's cancellation.
func (s *Store) archiveWorkLineage(ctx context.Context, id seam.OpaqueID) ([]seam.OpaqueID, error) {
	out := []seam.OpaqueID{id}
	seen := map[seam.OpaqueID]bool{id: true}
	for current := id; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		link, found := committedRolloverInto(current)
		if !found {
			slog.Default().Info("conversation.archive.lineage_walked", "module", string(seam.ModuleConversation), "conversation_id", id,
				"conversations", len(out), "ended_at", current, "cause", "no committed rollover continues into this conversation")
			return out, nil
		}
		next := link.Predecessor.ConversationID
		if seen[next] {
			slog.Default().Warn("conversation.archive.lineage_walked", "module", string(seam.ModuleConversation), "conversation_id", id,
				"conversations", len(out), "ended_at", current, "returns_to", next, "rollover_command_id", link.CommandID,
				"cause", "the recorded links return to a conversation already walked")
			return out, nil
		}
		if _, err := s.archiveTranscriptView(next); err != nil {
			slog.Default().Warn("conversation.archive.lineage_walked", "module", string(seam.ModuleConversation), "conversation_id", id,
				"conversations", len(out), "ended_at", current, "predecessor_conversation_id", next, "rollover_command_id", link.CommandID,
				"cause", err.Error(), "effect", "the predecessor and anything before it are left out of this action")
			return out, nil
		}
		seen[next] = true
		out = append(out, next)
		current = next
	}
}
