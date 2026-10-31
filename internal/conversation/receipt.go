package conversation

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecordReceiptCoordinates names the conversation, command and message a
// non-completed outcome belongs to.
type RecordReceiptCoordinates struct {
	ConversationID string
	CommandID      string
	MessageID      string
}

// recordNonCompleted ends an operation with a non-completed outcome. The
// result, when there is one, becomes a line in the conversation transcript;
// the in-process reservation is settled.
func recordNonCompleted(ctx context.Context, l *homes.Homes, log *slog.Logger, operationID, receiptID string, outcome string, coords RecordReceiptCoordinates, result *seam.Result, fileStores ...*TranscriptFiles) error {
	if l == nil {
		return errors.New("conversation: nil homes")
	}
	if outcome == "completed" {
		return errors.New("conversation: a non-completed outcome is required")
	}
	if err := guardOriginalDispatch(ctx, operationID); err != nil {
		return err
	}
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return err
	}
	if len(fileStores) > 0 && fileStores[0] != nil {
		files = fileStores[0]
	}
	head, headErr := transcriptHead(ctx, files, coords.ConversationID)
	if result != nil {
		if err := appendTerminalResultWithFiles(ctx, *result, files, "", result.SentKeyframe, result.HostPromptAppends); err != nil {
			return err
		}
	}
	if err := settleDispatchIntent(ctx, operationID, outcome); err != nil {
		return err
	}
	attrs := []any{"module", "conversation", "operation_id", operationID, "receipt_id", receiptID, "outcome", outcome,
		"conversation_id", coords.ConversationID, "head_advanced", false}
	if headErr == nil {
		attrs = append(attrs, "generation", head.Generation, "head_id", head.HeadID)
	}
	conversationLogger(log).Info("conversation receipt", attrs...)
	return nil
}
