package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// copyBranchHistory writes the copied pairs into the new conversation with
// fresh message and head identities, one head per copied generation. As for
// a committed turn, bodies go to the conversation's transcript file and the
// transcript file holds the body. The copies carry no operation, receipt or
// admission time:
// those belong to the source turn that produced them.
func copyBranchHistory(ctx context.Context, files *TranscriptFiles, conversationID string, pairs []branchPair) error {
	if len(pairs) == 0 {
		return nil
	}
	copies := make([]Message, 0, 2*len(pairs))
	for _, pair := range pairs {
		for _, source := range []Message{pair.user, pair.assistant} {
			message := source
			message.MessageID = string(seam.NewOpaqueID())
			message.ConversationID = conversationID
			message.OperationID = ""
			message.AcceptedAt = nil
			copies = append(copies, message)
		}
	}
	files, err := settledFiles(files)
	if err != nil {
		return err
	}
	// The batch validates these exact copy coordinates before it writes.
	// Head publication needs only the IDs, roles and generations we supplied.
	if _, err := files.AppendCopiedMessages(ctx, conversationID, copies); err != nil {
		return fmt.Errorf("conversation: copy branch history bodies: %w", err)
	}
	committedAt := time.Now().UTC()
	for _, message := range copies {
		if message.Role != "assistant" {
			continue
		}
		head := makeHead(conversationID, newUUID(), message.Generation, message.MessageID, committedAt)
		if err := files.AppendFact(ctx, conversationID, factHead, head); err != nil {
			return fmt.Errorf("conversation: write branch head %d: %w", message.Generation, err)
		}
	}
	return nil
}
