package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shared commit body: it keeps the normal command/generation guards. Its caller
// owns the recovery bookkeeping around it.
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
	if err := validateCommitPayload(req); err != nil {
		return result, err
	}
	writer, unlock, err := files.admitCommitWriter(ctx, req.ConversationID)
	if err != nil {
		return result, uncertainCommitError(err)
	}
	defer func() {
		unlock()
		writer.close(err)
	}()
	ctx = context.WithValue(ctx, transcriptWriterKey{}, writer)
	newGeneration := req.ExpectedGeneration + 1
	priorLine, found, err := writer.lookup(ctx, resultEntryID(req.ConversationID, req.OperationID, newGeneration))
	if err != nil {
		return result, uncertainCommitError(err)
	}
	if found && (priorLine.Kind != "result" || priorLine.OperationID != req.OperationID || priorLine.ConversationGeneration != newGeneration) {
		return result, uncertainCommitError(sidecarFailure(transcriptIndexEvidenceUnreadable, nil))
	}
	prior := priorLine.Result
	defer func() {
		if found && err != nil {
			err = uncertainCommitError(err)
		}
	}()
	if !found {
		if err := validateDispatchCommit(ctx, req); err != nil {
			return result, err
		}
	}
	committed := writer.folds.committed
	if err := committed.root.refusal(); err != nil {
		return result, uncertainCommitError(err)
	}
	old := committed.root.Head
	if old.HeadID == "" {
		return result, uncertainCommitError(&NotFoundError{ConversationID: req.ConversationID})
	}
	result.OldHead = old
	if old.Generation != req.ExpectedGeneration && !found {
		return result, &StaleGenerationError{Expected: req.ExpectedGeneration, Current: old.Generation}
	}
	if in, ok := dispatchIntentFor(req.OperationID); ok && !found && !in.Active && terminalOperationState(in.State) {
		return result, &DuplicateCommandError{CommandID: req.CommandID}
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
	newHeadID := newUUID()
	if found {
		var priorResult seam.Result
		if err := json.Unmarshal(prior, &priorResult); err != nil {
			return result, err
		}
		if string(priorResult.ConversationID) != req.ConversationID || string(priorResult.OperationID) != req.OperationID ||
			int64(priorResult.ConversationGeneration) != newGeneration || priorResult.ConversationHeadID == "" {
			return result, fmt.Errorf("retry terminal transcript body has inconsistent commit coordinates")
		}
		newHeadID = string(priorResult.ConversationHeadID)
	}
	newHead := makeHead(req.ConversationID, newHeadID, newGeneration, req.AssistantMessage.MessageID, time.Now().UTC())
	result.NewHead, result.ReceiptID = newHead, req.ReceiptID
	native, err := completedNativeSession(req, newHead)
	if err != nil {
		return result, err
	}
	// Prepare native continuation before the result boundary. It is qualified by
	// the exact new head and cannot be used while that head remains uncommitted.
	if !found {
		if err := appendNativeSession(ctx, files, req.ConversationID, native); err != nil {
			return result, err
		}
	}
	if err := appendCommittedResult(ctx, req, result); err != nil {
		return result, commitPublicationError(err)
	}
	// The batch route reader holds commitMu as well as the catalog action
	// owner. Publish head invalidation before releasing this commit boundary.
	if !found {
		hub.bumpCatalog(ctx)
	}
	// Return the canonical committed metadata, not this invocation's clock.
	// The exact historical head may no longer be the newest head on a retry.
	var retained committedIndexPair
	if err := readCommittedPage(ctx, writer.pin, committedPairKey(newGeneration), &retained, true, &writer.receipt.transcriptIndexReadReport); err != nil {
		return result, uncertainCommitError(err)
	}
	head := retained.Head
	if head.HeadID != newHead.HeadID || head.Generation != newHead.Generation || head.MessageID != newHead.MessageID {
		return result, uncertainCommitError(fmt.Errorf("committed result has no exact retained head metadata"))
	}
	newHead, result.NewHead = head, head
	// Result is now the durable authority. Derived head facts and in-process
	// bookkeeping must never turn a successful commit into a reported rollback.
	if !found {
		if err := files.AppendFact(ctx, req.ConversationID, factHead, newHead); err != nil {
			slog.Warn("conversation committed result; trailing head fact unavailable", "module", "conversation", "receipt", true,
				"conversation_id", req.ConversationID, "operation_id", req.OperationID, "head_id", newHead.HeadID,
				"effect", "head is reconstructed from the committed result", "cause", err)
		}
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
