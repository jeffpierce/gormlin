package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shared transaction-local commit retains normal command/generation guards.
// Its caller owns the final commit and any atomic recovery bookkeeping.
func commitPairTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest) (CommitResult, error) {
	var result CommitResult
	if req.Outcome == "" {
		req.Outcome = "completed"
	}
	files, err := settledFiles(req.TranscriptFiles)
	if err != nil {
		return result, err
	}
	req.TranscriptFiles = files
	if err := validateDispatchCommitTx(ctx, tx, req); err != nil {
		return result, err
	}
	old, err := transcriptHead(ctx, files, req.ConversationID)
	if err != nil {
		return result, fmt.Errorf("conversation: read head: %w", err)
	}
	result.OldHead = old
	if old.Generation != req.ExpectedGeneration {
		return result, &StaleGenerationError{Expected: req.ExpectedGeneration, Current: old.Generation}
	}
	if in, ok := dispatchIntentFor(req.OperationID); ok && !in.Active && terminalOperationState(in.State) {
		return result, &DuplicateCommandError{CommandID: req.CommandID}
	}

	newGeneration := old.Generation + 1
	req.UserMessage, _, err = files.AppendMessage(ctx, Message{
		MessageID: req.UserMessage.MessageID, ConversationID: req.ConversationID, Content: req.UserMessage.Content,
		CreatedAt: req.UserMessage.CreatedAt, InboxItems: req.UserMessage.InboxItems, AcceptedAt: req.UserMessage.AcceptedAt,
		WorkingTurns: req.UserMessage.WorkingTurns, Provenance: req.UserMessage.Provenance,
		AgentDefinition: req.UserMessage.AgentDefinition, FinalAssistantReport: req.UserMessage.FinalAssistantReport,
		SentKeyframe: req.UserMessage.SentKeyframe, HostPromptAppends: req.UserMessage.HostPromptAppends,
	}, newGeneration, "user", req.OperationID)
	if err != nil {
		return result, fmt.Errorf("append canonical user transcript body: %w", err)
	}
	req.AssistantMessage, _, err = files.AppendMessage(ctx, Message{
		MessageID: req.AssistantMessage.MessageID, ConversationID: req.ConversationID, Content: req.AssistantMessage.Content,
		CreatedAt: req.AssistantMessage.CreatedAt, InboxItems: req.AssistantMessage.InboxItems, AcceptedAt: req.AssistantMessage.AcceptedAt,
		Outcome: req.AssistantMessage.Outcome, WorkingTurns: req.AssistantMessage.WorkingTurns, Provenance: req.AssistantMessage.Provenance,
		AgentDefinition: req.AssistantMessage.AgentDefinition, FinalAssistantReport: req.AssistantMessage.FinalAssistantReport,
		SentKeyframe: req.SentKeyframe, HostPromptAppends: req.HostPromptAppends,
	}, newGeneration, "assistant", req.OperationID)
	if err != nil {
		return result, fmt.Errorf("append canonical assistant transcript body: %w", err)
	}
	newHeadID := newUUID()
	if len(req.Result) > 0 {
		prior, inputDigest, found, findErr := files.FindResult(ctx, req.ConversationID, req.OperationID, newGeneration)
		if findErr != nil {
			return result, fmt.Errorf("find retry terminal transcript body: %w", findErr)
		}
		if found {
			if inputDigest != digestID(string(req.Result)) {
				return result, fmt.Errorf("terminal transcript retry for operation %s has different input", req.OperationID)
			}
			var priorResult seam.Result
			if err := json.Unmarshal(prior, &priorResult); err != nil {
				return result, fmt.Errorf("decode retry terminal transcript body: %w", err)
			}
			if string(priorResult.ConversationID) != req.ConversationID || string(priorResult.OperationID) != req.OperationID ||
				int64(priorResult.ConversationGeneration) != newGeneration || priorResult.ConversationHeadID == "" {
				return result, fmt.Errorf("retry terminal transcript body has inconsistent commit coordinates")
			}
			newHeadID = string(priorResult.ConversationHeadID)
		}
	}
	newHead := makeHead(req.ConversationID, newHeadID, newGeneration, req.AssistantMessage.MessageID, time.Now().UTC())
	result.NewHead, result.ReceiptID = newHead, req.ReceiptID
	// The turn is committed when its result line is written; the head fact
	// follows it.
	if err := appendCommittedResultTx(ctx, tx, req, result); err != nil {
		return result, err
	}
	if err := files.AppendFact(ctx, req.ConversationID, factHead, newHead); err != nil {
		return result, fmt.Errorf("conversation: write head: %w", err)
	}
	updateDispatchIntent(req.OperationID, func(d *dispatchIntent) { d.PairCommitted = true })
	if err := settleDispatchIntentTx(ctx, tx, req.OperationID, req.Outcome); err != nil {
		return result, err
	}
	return result, nil
}

// commitCompletedTx keeps the recovery-adoption path tied to the completed
// outcome while the transaction body is shared with automatic partial
// settlement.
func commitCompletedTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest) (CommitResult, error) {
	req.Outcome = "completed"
	return commitPairTx(ctx, tx, req)
}
