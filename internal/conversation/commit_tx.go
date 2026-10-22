package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// Shared transaction-local commit retains normal command/generation guards.
// Its caller owns the final commit and any atomic recovery bookkeeping.
func commitPairTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest) (CommitResult, error) {
	var result CommitResult
	if req.Outcome == "" {
		req.Outcome = "completed"
	}
	if err := validateDispatchCommitTx(ctx, tx, req); err != nil {
		return result, err
	}
	old, err := readHead(ctx, tx, req.ConversationID)
	if err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: read head: %w", err))
	}
	result.OldHead = old
	if old.Generation != req.ExpectedGeneration {
		return result, &StaleGenerationError{Expected: req.ExpectedGeneration, Current: old.Generation}
	}

	existingOperation, err := operationForCommand(ctx, tx, req.CommandID)
	if err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: check command: %w", err))
	}
	if existingOperation.ID != "" &&
		(existingOperation.ID != req.OperationID || terminalOperationState(existingOperation.State)) {
		return result, &DuplicateCommandError{CommandID: req.CommandID}
	}

	newGeneration := old.Generation + 1
	var userTranscriptRef, assistantTranscriptRef TranscriptFileRef
	if req.TranscriptFiles != nil {
		req.UserMessage, userTranscriptRef, err = req.TranscriptFiles.AppendMessage(ctx, Message{
			MessageID: req.UserMessage.MessageID, ConversationID: req.ConversationID, Content: req.UserMessage.Content,
			CreatedAt: req.UserMessage.CreatedAt, InboxItems: req.UserMessage.InboxItems, AcceptedAt: req.UserMessage.AcceptedAt,
			WorkingTurns: req.UserMessage.WorkingTurns, Provenance: req.UserMessage.Provenance,
			AgentDefinition: req.UserMessage.AgentDefinition, FinalAssistantReport: req.UserMessage.FinalAssistantReport,
			SentKeyframe: req.UserMessage.SentKeyframe, HostPromptAppends: req.UserMessage.HostPromptAppends,
		}, newGeneration, "user", req.OperationID)
		if err != nil {
			return result, fmt.Errorf("append canonical user transcript body: %w", err)
		}
		req.AssistantMessage, assistantTranscriptRef, err = req.TranscriptFiles.AppendMessage(ctx, Message{
			MessageID: req.AssistantMessage.MessageID, ConversationID: req.ConversationID, Content: req.AssistantMessage.Content,
			CreatedAt: req.AssistantMessage.CreatedAt, InboxItems: req.AssistantMessage.InboxItems, AcceptedAt: req.AssistantMessage.AcceptedAt,
			WorkingTurns: req.AssistantMessage.WorkingTurns, Provenance: req.AssistantMessage.Provenance,
			AgentDefinition: req.AssistantMessage.AgentDefinition, FinalAssistantReport: req.AssistantMessage.FinalAssistantReport,
			SentKeyframe: req.SentKeyframe, HostPromptAppends: req.HostPromptAppends,
		}, newGeneration, "assistant", req.OperationID)
		if err != nil {
			return result, fmt.Errorf("append canonical assistant transcript body: %w", err)
		}
	}
	newHeadID := newUUID()
	if req.TranscriptFiles != nil && len(req.Result) > 0 {
		prior, inputDigest, found, findErr := req.TranscriptFiles.FindResult(ctx, req.ConversationID, req.OperationID, newGeneration)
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
	now := time.Now().UTC()
	newHead := makeHead(req.ConversationID, newHeadID, newGeneration, req.AssistantMessage.MessageID, now)
	terminalAt := now.Format(time.RFC3339Nano)
	acceptedAt, err := operationAcceptedAtTx(ctx, tx, req.OperationID, terminalAt)
	if err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: read operation acceptance time: %w", err))
	}

	if req.TranscriptFiles != nil {
		req.UserMessage.Content = []byte("null")
	}
	if err := insertMessage(ctx, tx, req.UserMessage, req.ConversationID, newGeneration, "user"); err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: insert user message: %w", err))
	}
	if req.TranscriptFiles != nil {
		if err := writeTranscriptRefTx(ctx, tx, req.ConversationID, "message", req.UserMessage.MessageID, newGeneration, userTranscriptRef); err != nil {
			return result, err
		}
	}
	if req.TranscriptFiles != nil {
		req.AssistantMessage.Content = []byte("null")
	}
	if err := insertMessage(ctx, tx, req.AssistantMessage, req.ConversationID, newGeneration, "assistant"); err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: insert assistant message: %w", err))
	}
	if req.TranscriptFiles != nil {
		if err := writeTranscriptRefTx(ctx, tx, req.ConversationID, "message", req.AssistantMessage.MessageID, newGeneration, assistantTranscriptRef); err != nil {
			return result, err
		}
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO conversation_heads (conversation_id, head_id, generation, committed_at, message_id) VALUES (?, ?, ?, ?, ?)`,
		req.ConversationID, newHeadID, newGeneration, terminalAt, req.AssistantMessage.MessageID); err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: insert head: %w", err))
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO operations (operation_id, command_id, conversation_id, message_id, state, accepted_at, terminal_at, config_revision)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(operation_id) DO UPDATE SET
			command_id = excluded.command_id,
			conversation_id = excluded.conversation_id,
			message_id = excluded.message_id,
			state = excluded.state,
			accepted_at = excluded.accepted_at,
			terminal_at = excluded.terminal_at,
			config_revision = excluded.config_revision`,
		req.OperationID, req.CommandID, req.ConversationID, req.AssistantMessage.MessageID, req.Outcome,
		acceptedAt, terminalAt, int64(req.ConfigRevision)); err != nil {
		if isUniqueViolation(err) {
			return result, &DuplicateCommandError{CommandID: req.CommandID}
		}
		return result, preserveLedgerError(fmt.Errorf("conversation: upsert operation: %w", err))
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO receipts (receipt_id, operation_id, receipt_json, outcome, created_at) VALUES (?, ?, ?, ?, ?)`,
		req.ReceiptID, req.OperationID, string(req.Receipt), req.Outcome, terminalAt); err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: insert receipt: %w", err))
	}
	if _, err := tx.Exec(ctx, `UPDATE provider_attempts SET state = ? WHERE operation_id = ? AND state = 'pending'`, attemptState(req.Outcome), req.OperationID); err != nil {
		return result, preserveLedgerError(fmt.Errorf("settle provider attempt: %w", err))
	}
	result.NewHead, result.ReceiptID = newHead, req.ReceiptID
	if err := consumeRecoveryGrant(ctx, tx, req.OperationID, req.Receipt); err != nil {
		return result, err
	}
	if err := usage.LinkReceipt(ctx, tx, req.Receipt); err != nil {
		return result, fmt.Errorf("link usage receipt: %w", err)
	}
	if err := bumpCatalogRevisionTx(ctx, tx); err != nil {
		return result, fmt.Errorf("advance conversation catalog: %w", err)
	}
	if err := appendCommittedResultTx(ctx, tx, req, result); err != nil {
		return result, err
	}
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
