package conversation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Shared commit body: it writes the pair and the result line at the next
// generation. Its caller owns the recovery bookkeeping around it.
func commitPairCore(ctx context.Context, req CommitRequest) (result CommitResult, err error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	if req.Outcome == "" {
		req.Outcome = "completed"
	}
	files, err := settledFiles(req.TranscriptFiles)
	if err != nil {
		return result, err
	}
	req.TranscriptFiles = files
	defer files.lockCommit(req.ConversationID, "commit_pair")()
	// The result line is what commits the turn (appendCommittedResult writes
	// none for an empty result): without it the pair would be written and
	// nothing committed.
	if len(req.Result) == 0 {
		return result, errors.New("conversation commit requires its terminal result")
	}
	newGeneration := req.ExpectedGeneration + 1
	old, err := transcriptHead(ctx, files, req.ConversationID)
	if err != nil {
		return result, fmt.Errorf("conversation: read head: %w", err)
	}
	result.OldHead = old
	// The pair is numbered by generation: a second pair at a generation that
	// is already committed replaces the first in every reader
	// (committedFold.commit), so a head that moved is refused, not overwritten.
	if old.Generation != req.ExpectedGeneration {
		return result, &StaleGenerationError{Expected: req.ExpectedGeneration, Current: old.Generation}
	}

	if req.UserMessage.Provenance == nil {
		req.UserMessage.Provenance = commitProvenance(req.OperationID)
	}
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
	newHead := makeHead(req.ConversationID, newUUID(), newGeneration, req.AssistantMessage.MessageID, time.Now().UTC())
	result.NewHead, result.ReceiptID = newHead, req.ReceiptID
	native, err := completedNativeSession(req, newHead)
	if err != nil {
		return result, err
	}
	// Prepare native continuation before the result boundary. It is qualified by
	// the exact new head and cannot be used while that head remains uncommitted.
	if err := appendNativeSession(ctx, files, req.ConversationID, native); err != nil {
		return result, err
	}
	if err := appendCommittedResult(ctx, req, result); err != nil {
		return result, err
	}
	// The batch route reader holds commitMu as well as the catalog action
	// owner. Publish head invalidation before releasing this commit boundary.
	hub.bumpCatalog(ctx)
	// The result line is written, so the turn is committed and newHead is the
	// head it wrote; nothing is read back. Derived head facts and in-process
	// bookkeeping must never turn a successful commit into a reported rollback.
	if err := files.AppendFact(ctx, req.ConversationID, factHead, newHead); err != nil {
		slog.Warn("conversation committed result; trailing head fact unavailable", "module", "conversation", "receipt", true,
			"conversation_id", req.ConversationID, "operation_id", req.OperationID, "head_id", newHead.HeadID,
			"effect", "head is reconstructed from the committed result", "cause", err)
	}
	updateDispatchIntent(req.OperationID, func(d *dispatchIntent) { d.PairCommitted = true })
	if err := settleDispatchIntent(ctx, req.OperationID, req.Outcome); err != nil {
		slog.Warn("conversation committed result; live settlement incomplete", "module", "conversation", "receipt", true,
			"operation_id", req.OperationID, "head_id", newHead.HeadID, "cause", err)
	}
	return result, nil
}

// commitCompleted keeps the recovery-adoption path tied to the completed
// outcome while the commit body is shared with automatic partial
// settlement.
func commitCompleted(ctx context.Context, req CommitRequest) (CommitResult, error) {
	req.Outcome = "completed"
	return commitPairCore(ctx, req)
}
