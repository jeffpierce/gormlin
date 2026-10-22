package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// copyBranchHistoryTx writes the copied pairs into the new conversation with
// fresh message and head identities, one head per copied generation. As for
// a committed turn, bodies go to the conversation's transcript file and the
// ledger keeps only references; without transcript files the body stays in
// the message row. The copies carry no operation, receipt or admission time:
// those belong to the source turn that produced them.
func copyBranchHistoryTx(ctx context.Context, tx *ledger.WriteTx, files *TranscriptFiles, conversationID string, pairs []branchPair) error {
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
	var refs []TranscriptFileRef
	if files != nil {
		var err error
		if refs, err = files.AppendCopiedMessages(ctx, conversationID, copies); err != nil {
			return fmt.Errorf("conversation: copy branch history bodies: %w", err)
		}
	}
	committedAt := time.Now().UTC().Format(time.RFC3339Nano)
	for i, message := range copies {
		row := message
		if files != nil {
			row.Content = []byte("null")
		}
		if err := insertMessage(ctx, tx, row, conversationID, message.Generation, message.Role); err != nil {
			return fmt.Errorf("conversation: insert branch message %d/%s: %w", message.Generation, message.Role, err)
		}
		if files != nil {
			if err := writeTranscriptRefTx(ctx, tx, conversationID, "message", message.MessageID, message.Generation, refs[i]); err != nil {
				return err
			}
		}
		if message.Role != "assistant" {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversation_heads (conversation_id, head_id, generation, committed_at, message_id) VALUES (?, ?, ?, ?, ?)`,
			conversationID, newUUID(), message.Generation, committedAt, message.MessageID); err != nil {
			return fmt.Errorf("conversation: insert branch head %d: %w", message.Generation, err)
		}
	}
	return nil
}
