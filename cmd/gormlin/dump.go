package main

// dump.go — the --dump-transcript output path, moved out of boot.go by the
// wave-2 join to keep boot.go under the 300-line house limit once the window
// route was wired in. Same package, no behavior change.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// transcriptDump is the --dump-transcript output. The conversation tables
// store no credential material and this dump adds none; transcript bodies
// are exactly the diagnostic being requested, so bodies_included is true.
type transcriptDump struct {
	Schema          string        `json:"schema"`
	StandingAgentID string        `json:"standing_agent_id"`
	ConversationID  string        `json:"conversation_id"`
	HeadID          string        `json:"head_id"`
	Generation      int64         `json:"generation"`
	MessageCount    int           `json:"message_count"`
	Messages        []dumpMessage `json:"messages"`
	Redaction       dumpRedaction `json:"redaction"`
}

type dumpMessage struct {
	MessageID  string          `json:"message_id"`
	Generation int64           `json:"generation"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	CreatedAt  time.Time       `json:"created_at"`
}

type dumpRedaction struct {
	SecretsExcluded bool `json:"secrets_excluded"`
	BodiesIncluded  bool `json:"bodies_included"`
}

// dumpTranscript reads the standing main through conversation.LoadTranscript
// and prints it as indented JSON on stdout, making the transcript contents
// observable without a GUI.
func dumpTranscript(ctx context.Context, stdout io.Writer, l *homes.Homes, conversationID string) error {
	t, err := conversation.LoadTranscript(ctx, l, conversationID)
	if err != nil {
		return err
	}
	messages := make([]dumpMessage, 0, len(t.Messages))
	for _, m := range t.Messages {
		messages = append(messages, dumpMessage{
			MessageID: m.MessageID, Generation: m.Generation, Role: m.Role,
			Content: m.Content, CreatedAt: m.CreatedAt,
		})
	}
	dump := transcriptDump{
		Schema:          "gormlin.transcript.dump.v1",
		StandingAgentID: t.StandingAgentID,
		ConversationID:  t.ConversationID,
		HeadID:          t.HeadID,
		Generation:      t.Generation,
		MessageCount:    len(messages),
		Messages:        messages,
		Redaction:       dumpRedaction{SecretsExcluded: true, BodiesIncluded: true},
	}
	encoded, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		return fmt.Errorf("encode transcript dump: %w", err)
	}
	_, err = fmt.Fprintln(stdout, string(encoded))
	return err
}
