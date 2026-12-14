package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const rolloverHandoffAck = "Handoff recorded by the host. Continuing from it."

type rolloverHandoffIDs struct{ user, assistant string }

// rolloverHandoffEntryIDs are deterministic so a retried commit's head names
// the same assistant message.
func rolloverHandoffEntryIDs(successorID string) rolloverHandoffIDs {
	return rolloverHandoffIDs{
		user:      digestID(successorID + "\x00rollover-handoff\x00user"),
		assistant: digestID(successorID + "\x00rollover-handoff\x00assistant"),
	}
}

// writeRolloverHandoff records the retained handoff (with the Palace
// orientation it carried) as generation 1 of the successor: the first
// transcript entry, so the model keeps seeing it as ordinary history and a later
// compaction summarizes it like any turn. A retried commit writes the pair
// again, with the same entry ids. The 2 MiB cap is enforced when the
// handoff is retained; the receipt is written here with the entry it became.
func (s *Store) writeRolloverHandoff(ctx context.Context, files *TranscriptFiles, fact rolloverFact) (string, error) {
	succ := fact.View.Successor
	ids := rolloverHandoffEntryIDs(string(succ.ConversationID))
	user, err := encodeContent(contentPtr(fact.View.Bootstrap))
	if err != nil {
		return "", err
	}
	reply, err := encodeContent(contentPtr(rolloverHandoffAck))
	if err != nil {
		return "", err
	}
	provenance := &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated, ProducerKind: "context.rollover",
		ConversationID: fact.View.Predecessor.ConversationID}
	at := fact.View.UpdatedAt
	id := string(succ.ConversationID)
	_, err = files.AppendCopiedMessages(ctx, id, []Message{
		{MessageID: ids.user, ConversationID: id, Generation: 1, Role: "user", Outcome: seam.OutcomeCompleted,
			CreatedAt: at, Content: user, Provenance: provenance},
		{MessageID: ids.assistant, ConversationID: id, Generation: 1, Role: "assistant", Outcome: seam.OutcomeCompleted,
			CreatedAt: at, Content: reply, Provenance: provenance},
	})
	if err != nil {
		return "", fmt.Errorf("conversation: write rollover handoff entry: %w", err)
	}
	s.log.Info("conversation.context_rollover.handoff_entry_written", "module", "conversation", "receipt", true,
		"command_id", fact.View.CommandID, "successor_conversation_id", succ.ConversationID,
		"entry_id", messageEntryID(id, 1, "user"), "message_id", ids.user, "handoff_bytes", len(fact.View.Bootstrap))
	return ids.assistant, nil
}

func contentPtr(text string) *seam.Content {
	content := seam.TextContent(text)
	return &content
}
