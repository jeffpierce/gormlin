package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CommitPartial atomically retains the accepted input, honest partial
// assistant content, terminal result/receipt, provider-attempt settlement,
// and the advanced conversation head.
func CommitPartial(ctx context.Context, l *homes.Homes, log *slog.Logger, req CommitRequest) (CommitResult, error) {
	if req.Outcome != string(seam.OutcomeFailed) && req.Outcome != string(seam.OutcomeCancelled) && req.Outcome != string(seam.OutcomeInterrupted) {
		return CommitResult{}, errors.New("conversation: partial commit requires failed, cancelled, or interrupted outcome")
	}
	return commitPair(ctx, l, log, req)
}

func attemptState(outcome string) string {
	switch outcome {
	case string(seam.OutcomeCompleted):
		return "completed"
	case string(seam.OutcomeCancelled):
		return "settled_cancelled"
	case string(seam.OutcomeInterrupted):
		return "settled_interrupted"
	default:
		return "settled_failed"
	}
}

func (s *Store) CommitPartial(ctx context.Context, res seam.Result, rec seam.Receipt, input seam.Content) (seam.Commit, error) {
	if res.Response == nil {
		return seam.Commit{}, errors.New("conversation: partial result has no retained assistant content")
	}
	res.PartialCommitted = true
	resultJSON, err := json.Marshal(res)
	if err != nil {
		return seam.Commit{}, err
	}
	receiptJSON, err := json.Marshal(rec)
	if err != nil {
		return seam.Commit{}, fmt.Errorf("conversation: marshal partial receipt %q: %w", rec.ReceiptID, err)
	}
	userContent, err := encodeContent(&input)
	if err != nil {
		return seam.Commit{}, err
	}
	assistantContent, err := encodeContent(res.Response)
	if err != nil {
		return seam.Commit{}, err
	}
	inboxItems, err := acceptedInboxItems(res.OperationID)
	if err != nil {
		return seam.Commit{}, err
	}
	committed, err := CommitPartial(ctx, s.homes, s.log, CommitRequest{
		Outcome: string(res.Outcome), ConversationID: string(res.ConversationID),
		OperationID: string(res.OperationID), CommandID: string(rec.CommandID),
		ExpectedGeneration: int64(res.ConversationGeneration),
		UserMessage:        Message{MessageID: string(res.MessageID), Content: userContent, InboxItems: inboxItems, WorkingTurns: res.WorkingTurns},
		AssistantMessage: Message{MessageID: string(seam.NewOpaqueID()), Content: assistantContent,
			Outcome: res.Outcome, WorkingTurns: res.WorkingTurns, FinalAssistantReport: res.FinalAssistantReport,
			SentKeyframe: res.SentKeyframe, HostPromptAppends: res.HostPromptAppends},
		Receipt: receiptJSON, Result: resultJSON, SentKeyframe: res.SentKeyframe, HostPromptAppends: res.HostPromptAppends, ReceiptID: string(rec.ReceiptID),
		ConfigRevision:  revisionValue(res.ConfigRevision),
		TranscriptFiles: s.transcriptFiles,
	})
	if err != nil {
		return seam.Commit{}, commitError(err)
	}
	return seam.Commit{HeadID: seam.OpaqueID(committed.NewHead.HeadID), Generation: int(committed.NewHead.Generation)}, nil
}
