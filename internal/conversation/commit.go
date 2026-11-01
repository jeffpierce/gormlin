package conversation

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CommitRequest is the complete input to one head-advancing conversation commit.
// ExpectedGeneration is the generation read by the caller; commitPairCore
// compares it with the transcript's head before writing.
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

// CommitCompleted writes the turn's result lines (two messages, the new head
// and its receipt) to the conversation's transcript file. The turn is
// committed when those lines are written.
func CommitCompleted(ctx context.Context, l *homes.Homes, log *slog.Logger, req CommitRequest) (CommitResult, error) {
	req.Outcome = "completed"
	return commitPair(ctx, l, log, req)
}

func commitPair(ctx context.Context, l *homes.Homes, log *slog.Logger, req CommitRequest) (CommitResult, error) {
	if l == nil {
		return CommitResult{}, errors.New("conversation: commit has no data root homes")
	}
	result, err := commitPairCore(ctx, req)
	if err != nil {
		return result, err
	}
	logger := conversationLogger(log)
	logger.Info("conversation commit", "module", "conversation", "receipt", true,
		"operation_id", req.OperationID, "receipt_id", req.ReceiptID,
		"outcome", req.Outcome, "old_generation", result.OldHead.Generation, "new_generation", result.NewHead.Generation, "head_id", result.NewHead.HeadID)
	return result, nil
}

// readHead is the conversation's current head, from its transcript file.
func readHead(ctx context.Context, conversationID string) (Head, error) {
	return transcriptHead(ctx, defaultTranscriptFiles(), conversationID)
}

func terminalOperationState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "held", "interrupted":
		return true
	default:
		return false
	}
}

func makeHead(conversationID, headID string, generation int64, messageID string, committedAt time.Time) Head {
	return Head{ConversationID: conversationID, HeadID: headID, Generation: generation, CommittedAt: committedAt, MessageID: messageID}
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
