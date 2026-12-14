package conversation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transcript is the reply returned for one conversation.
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
func LoadTranscript(ctx context.Context, l *homes.Homes, conversationID string) (Transcript, error) {
	files, _, err := transcriptFilesForAuthority(ctx, l)
	if err != nil {
		return Transcript{}, err
	}
	return loadTranscriptWithFiles(ctx, conversationID, files)
}

func loadTranscriptWithFiles(ctx context.Context, conversationID string, files *TranscriptFiles) (Transcript, error) {
	return loadTranscript(ctx, conversationID, files)
}

// loadTranscript builds the transcript from files (or, when files is nil,
// from the default transcript folder): the committed messages as copies the
// caller owns, with each turn Gormlin stopped in before it replied in its
// place (modelMessagesAfter), and the continuation evidence a provider
// request is built from.
func loadTranscript(ctx context.Context, conversationID string, fileSets ...*TranscriptFiles) (Transcript, error) {
	files, err := settledFiles(fileSets...)
	if err != nil {
		return Transcript{}, err
	}
	head, messages, _, err := files.modelMessagesAfter(ctx, conversationID, 0)
	if err != nil {
		return Transcript{}, err
	}
	t, err := transcriptOf(ctx, files, conversationID, head, messages)
	if err != nil {
		return Transcript{}, err
	}
	continuation, err := readContinuation(ctx, files, conversationID, head.HeadID, head.Generation)
	if err != nil {
		return Transcript{}, fmt.Errorf("load continuation evidence: %w", err)
	}
	t.Continuation = continuation
	return t, nil
}

// loadTranscriptView is loadTranscript for the operator's hydrate reply, which
// puts the messages and nothing else on the wire. It reads neither the
// continuation evidence (the reply never carries it) nor copies of the
// messages: they share their parts with the parsed transcript and must not be
// changed (committedView).
func loadTranscriptView(ctx context.Context, conversationID string, fileSets ...*TranscriptFiles) (Transcript, error) {
	files, err := settledFiles(fileSets...)
	if err != nil {
		return Transcript{}, err
	}
	head, messages, err := files.committedView(ctx, conversationID)
	if err != nil {
		return Transcript{}, err
	}
	return transcriptOf(ctx, files, conversationID, head, messages)
}

func transcriptOf(ctx context.Context, files *TranscriptFiles, conversationID string, head Head, messages []Message) (Transcript, error) {
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, conversationID, factRoot, &root); err != nil {
		return Transcript{}, err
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
		Recovery:        nil, // failed-turn recovery is in process only; nothing is replayed after a restart
	}, nil
}
