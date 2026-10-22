package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transcript is the durable reply returned for one conversation.
//
// StandingAgentID was added by the w1 join: seam.Conversation requires the
// owning standing agent, the conversations table stores it, and the original
// leaf simply did not surface it.
type Transcript struct {
	ConversationID  string                     `json:"conversation_id"`
	StandingAgentID string                     `json:"standing_agent_id"`
	HeadID          string                     `json:"head_id"`
	Generation      int64                      `json:"generation"`
	Messages        []Message                  `json:"messages"`
	Continuation    *seam.ContinuationSnapshot `json:"-"`
	Recovery        *seam.HarnessRecovery      `json:"-"`
}

// NotFoundError reports that conversationID has no durable head.
type NotFoundError struct {
	ConversationID string
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("conversation %q not found", e.ConversationID)
}

// LoadTranscript reads one conversation snapshot from one ledger read
// transaction. The head query selects the latest generation; the message
// query uses the same read snapshot. Each generation is a committed user /
// assistant pair: role order is causal, while timestamps can be identical
// (or supplied by callers) and random message IDs carry no ordering meaning.
func LoadTranscript(ctx context.Context, l *ledger.Ledger, conversationID string) (Transcript, error) {
	files, enabled, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return Transcript{}, err
	}
	if !enabled {
		files = nil
	}
	return loadTranscriptWithFiles(ctx, l, conversationID, files)
}

func loadTranscriptWithFiles(ctx context.Context, l *ledger.Ledger, conversationID string, files *TranscriptFiles) (Transcript, error) {
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return Transcript{}, fmt.Errorf("begin transcript read: %w", err)
	}
	defer tx.Close()
	transcript, err := loadTranscriptTx(ctx, tx, conversationID)
	if err != nil {
		return Transcript{}, err
	}
	if files != nil {
		if err := hydrateTranscriptMessagesFromReader(ctx, tx, files, &transcript); err != nil {
			return Transcript{}, err
		}
	}
	return transcript, nil
}

func loadTranscriptTx(ctx context.Context, tx *ledger.ReadTx, conversationID string) (Transcript, error) {
	var headID, standingAgentID string
	var generation int64
	err := tx.QueryRow(ctx, `
		SELECT h.head_id, h.generation, c.standing_agent_id
		FROM conversation_heads h
		JOIN conversations c ON c.conversation_id = h.conversation_id
		WHERE h.conversation_id = ?
		ORDER BY h.generation DESC
		LIMIT 1`, conversationID).Scan(&headID, &generation, &standingAgentID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Transcript{}, &NotFoundError{ConversationID: conversationID}
		}
		return Transcript{}, fmt.Errorf("load conversation head %q: %w", conversationID, err)
	}

	continuation, err := readContinuation(ctx, tx, conversationID, headID)
	if err != nil {
		return Transcript{}, fmt.Errorf("load continuation evidence: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT message_id, conversation_id, generation, role, content_json, created_at
		FROM messages
		WHERE conversation_id = ?
		ORDER BY generation ASC,
			CASE role WHEN 'user' THEN 0 WHEN 'assistant' THEN 1 ELSE 2 END ASC,
			created_at ASC, message_id ASC`, conversationID)
	if err != nil {
		return Transcript{}, fmt.Errorf("load conversation messages %q: %w", conversationID, err)
	}
	defer rows.Close()

	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		var createdAt string
		var content []byte
		if err := rows.Scan(
			&message.MessageID,
			&message.ConversationID,
			&message.Generation,
			&message.Role,
			&content,
			&createdAt,
		); err != nil {
			return Transcript{}, fmt.Errorf("scan conversation message %q: %w", conversationID, err)
		}
		message.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
		if err != nil {
			return Transcript{}, fmt.Errorf("parse conversation message timestamp %q: %w", conversationID, err)
		}
		message.Content = content
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return Transcript{}, fmt.Errorf("iterate conversation messages %q: %w", conversationID, err)
	}
	if err := attachTranscriptOperationIDsTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load transcript operation identity %q: %w", conversationID, err)
	}
	if err := attachTranscriptSentKeyframesTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load transcript sent keyframes %q: %w", conversationID, err)
	}
	if err := attachTranscriptFinalReportsTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load transcript assistant reports %q: %w", conversationID, err)
	}
	if err := attachTranscriptInboxTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, err
	}
	if err := attachTranscriptProvenanceTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load transcript provenance %q: %w", conversationID, err)
	}
	if err := attachWorkingTurnsTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load working turns %q: %w", conversationID, err)
	}
	if err := attachTranscriptInstructionsTx(ctx, tx, conversationID, messages); err != nil {
		return Transcript{}, fmt.Errorf("load transcript instruction provenance: %w", err)
	}
	recovery, err := readHarnessRecoveryTx(ctx, tx, conversationID, headID, generation)
	if err != nil {
		return Transcript{}, fmt.Errorf("load failed-turn recovery %q: %w", conversationID, err)
	}

	slog.Default().Debug("conversation transcript loaded",
		"module", string(seam.ModuleConversation),
		"conversation_id", conversationID,
		"head_id", headID,
		"generation", generation,
		"count", len(messages),
		"recovery_attempts", recoveryCount(recovery),
		"recovery_truncated", recovery != nil && recovery.Truncated,
	)
	return Transcript{
		ConversationID:  conversationID,
		StandingAgentID: standingAgentID,
		HeadID:          headID,
		Generation:      generation,
		Messages:        messages,
		Continuation:    continuation,
		Recovery:        recovery,
	}, nil
}
