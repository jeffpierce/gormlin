package conversation

import (
	"context"
	"fmt"
	"log/slog"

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

// LoadTranscript reads one conversation from its transcript file: the head
// fact, the committed messages in causal order (each generation is a user /
// assistant pair; timestamps can be identical, so role order is causal), and
// the conversation's own facts. Nothing else is read.
func LoadTranscript(ctx context.Context, l *ledger.Ledger, conversationID string) (Transcript, error) {
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return Transcript{}, err
	}
	return loadTranscriptWithFiles(ctx, l, conversationID, files)
}

func loadTranscriptWithFiles(ctx context.Context, _ *ledger.Ledger, conversationID string, files *TranscriptFiles) (Transcript, error) {
	return loadTranscriptTx(ctx, nil, conversationID, files)
}

// loadTranscriptTx builds the transcript from files (or, when files is nil,
// from the default transcript folder). The reader argument is unused.
func loadTranscriptTx(ctx context.Context, _ *ledger.ReadTx, conversationID string, fileSets ...*TranscriptFiles) (Transcript, error) {
	files, err := settledFiles(fileSets...)
	if err != nil {
		return Transcript{}, err
	}
	head, err := transcriptHead(ctx, files, conversationID)
	if err != nil {
		return Transcript{}, err
	}
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, conversationID, factRoot, &root); err != nil {
		return Transcript{}, err
	}
	messages, err := files.Messages(ctx, conversationID)
	if err != nil {
		return Transcript{}, fmt.Errorf("load conversation messages %q: %w", conversationID, err)
	}
	continuation, err := readContinuation(ctx, nil, conversationID, head.HeadID)
	if err != nil {
		return Transcript{}, fmt.Errorf("load continuation evidence: %w", err)
	}
	slog.Default().Debug("conversation transcript loaded",
		"module", string(seam.ModuleConversation),
		"conversation_id", conversationID,
		"head_id", head.HeadID,
		"generation", head.Generation,
		"count", len(messages),
	)
	return Transcript{
		ConversationID:  conversationID,
		StandingAgentID: root.StandingAgentID,
		HeadID:          head.HeadID,
		Generation:      head.Generation,
		Messages:        messages,
		Continuation:    continuation,
		Recovery:        nil, // failed-turn recovery is in process only; nothing is replayed after a restart
	}, nil
}
