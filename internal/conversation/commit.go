package conversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CommitRequest is the complete input to one head-advancing conversation commit.
// ExpectedGeneration is the generation read by the caller; it is compared
// while the write transaction owns the ledger's write lock.
type CommitRequest struct {
	Outcome                   string
	ConversationID            string
	OperationID               string
	CommandID                 string
	ExpectedGeneration        int64
	UserMessage               Message
	AssistantMessage          Message
	Receipt                   json.RawMessage
	Result                    json.RawMessage
	SentKeyframe              *string
	HostPromptAppends         []seam.HostPromptAppend
	RecoverySourceOperationID string
	ReceiptID                 string
	ConfigRevision            uint64
	TranscriptFiles           *TranscriptFiles
}

// CommitResult contains the head before and after the atomic commit.
type CommitResult struct {
	OldHead   Head
	NewHead   Head
	ReceiptID string
}

// StaleGenerationError means that the caller's compare-and-swap generation
// no longer names the current conversation head.
type StaleGenerationError struct {
	Expected int64
	Current  int64
}

func (e *StaleGenerationError) Error() string {
	if e == nil {
		return "conversation: stale generation"
	}
	return fmt.Sprintf("conversation: stale generation: expected=%d current=%d", e.Expected, e.Current)
}

// DuplicateCommandError means that command identity was already used by a
// different operation. Command identity is the idempotency fence; it is not
// safe to replay a second operation under the same command ID.
type DuplicateCommandError struct {
	CommandID string
}

func (e *DuplicateCommandError) Error() string {
	if e == nil {
		return "conversation: duplicate command"
	}
	return fmt.Sprintf("conversation: duplicate command_id %q", e.CommandID)
}

// CommitCompleted writes the two messages, the new head, the completed
// operation, and its receipt in one BEGIN IMMEDIATE transaction. No statement
// that mutates the domain runs before the generation comparison or command
// identity check.
func CommitCompleted(ctx context.Context, l *ledger.Ledger, log *slog.Logger, req CommitRequest) (CommitResult, error) {
	req.Outcome = "completed"
	return commitPair(ctx, l, log, req)
}

func commitPair(ctx context.Context, l *ledger.Ledger, log *slog.Logger, req CommitRequest) (CommitResult, error) {
	var result CommitResult
	if l == nil {
		return result, errors.New("conversation: nil ledger")
	}

	tx, err := l.BeginWrite(ctx)
	if err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: begin write: %w", err))
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	result, err = commitPairTx(ctx, tx, req)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, preserveLedgerError(fmt.Errorf("conversation: commit write: %w", err))
	}
	committed = true

	logger := conversationLogger(log)
	logger.Info("conversation commit", "module", "conversation", "receipt", true,
		"operation_id", req.OperationID, "receipt_id", req.ReceiptID,
		"outcome", req.Outcome, "old_generation", result.OldHead.Generation, "new_generation", result.NewHead.Generation, "head_id", result.NewHead.HeadID)
	return result, nil
}

// RecordReceipt moved to receipt.go (wave-4 join: split for the 300-line
// house limit when the non-completed path gained its operations upsert).

func readHead(ctx context.Context, tx *ledger.WriteTx, conversationID string) (Head, error) {
	var head Head
	var committedAt string
	var messageID sql.NullString
	err := tx.QueryRow(ctx,
		`SELECT conversation_id, head_id, generation, committed_at, message_id FROM conversation_heads WHERE conversation_id = ? ORDER BY generation DESC, head_id DESC LIMIT 1`,
		conversationID).Scan(&head.ConversationID, &head.HeadID, &head.Generation, &committedAt, &messageID)
	if err != nil {
		return head, err
	}
	if committedAt != "" {
		head.CommittedAt, err = time.Parse(time.RFC3339Nano, committedAt)
		if err != nil {
			return head, fmt.Errorf("parse committed_at: %w", err)
		}
	}
	if messageID.Valid {
		head.MessageID = messageID.String
	}
	return head, nil
}

type operationRecord struct {
	ID    string
	State string
}

func operationForCommand(ctx context.Context, tx *ledger.WriteTx, commandID string) (operationRecord, error) {
	var operation operationRecord
	err := tx.QueryRow(ctx, `SELECT operation_id, state FROM operations WHERE command_id = ?`, commandID).Scan(&operation.ID, &operation.State)
	if errors.Is(err, sql.ErrNoRows) {
		return operationRecord{}, nil
	}
	return operation, err
}

func terminalOperationState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "held", "uncertain":
		return true
	default:
		return false
	}
}

func insertMessage(ctx context.Context, tx *ledger.WriteTx, message Message, conversationID string, generation int64, role string) error {
	if message.MessageID == "" {
		return errors.New("message ID is empty")
	}
	createdAt := message.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO messages (message_id, conversation_id, generation, role, content_json, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		message.MessageID, conversationID, generation, role, string(message.Content), createdAt.UTC().Format(time.RFC3339Nano))
	return err
}

func makeHead(conversationID, headID string, generation int64, messageID string, committedAt time.Time) Head {
	return Head{ConversationID: conversationID, HeadID: headID, Generation: generation, CommittedAt: committedAt, MessageID: messageID}
}

func preserveLedgerError(err error) error {
	var busy *ledger.BusyError
	if errors.As(err, &busy) {
		return busy
	}
	return err
}

func isUniqueViolation(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique") || strings.Contains(message, "constraint") && strings.Contains(message, "command")
}

func conversationLogger(log *slog.Logger) *slog.Logger {
	if log == nil {
		return slog.Default()
	}
	return log
}

func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("conversation: unable to mint head UUID: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
