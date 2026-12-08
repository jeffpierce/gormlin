package main

// dump.go owns the read-only transcript diagnostic and its stable JSON format.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// transcriptDump is the --dump-transcript output. The conversation tables
// are copied as stored, including arbitrary user/tool bodies that may contain
// credentials or other sensitive content. No redaction is applied.
type transcriptDump struct {
	Schema          string `json:"schema"`
	StandingAgentID string `json:"standing_agent_id"`
	ConversationID  string `json:"conversation_id"`
	HeadID          string `json:"head_id"`
	Generation      int64  `json:"generation"`
	MessageCount    int    `json:"message_count"`
}

type dumpMessage struct {
	MessageID  string          `json:"message_id"`
	Generation int64           `json:"generation"`
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	CreatedAt  time.Time       `json:"created_at"`
}

type dumpRedaction struct {
	SecretsExcluded bool   `json:"secrets_excluded"`
	BodiesIncluded  bool   `json:"bodies_included"`
	Notice          string `json:"notice"`
}

// dumpTranscript preserves explicit selection for existing in-package callers.
func dumpTranscript(ctx context.Context, stdout io.Writer, l *homes.Homes, conversationID string) error {
	if l == nil || l.Files == nil {
		return fmt.Errorf("transcript dump requires a data root")
	}
	return streamTranscriptDump(ctx, stdout, l.Files.Root(), conversationID)
}

// dumpBootTranscript is called before mutable boot stages and log-file setup.
func dumpBootTranscript(ctx context.Context, stdout io.Writer, root string, _ *slog.Logger) error {
	return streamTranscriptDump(ctx, stdout, root, "")
}

func streamTranscriptDump(ctx context.Context, stdout io.Writer, root, id string) error {
	first := true
	write := func(text string) error {
		_, err := io.WriteString(stdout, text)
		return err
	}
	err := conversation.StreamTranscriptSnapshot(ctx, root, id, func(t conversation.Transcript, count int) error {
		data, err := json.MarshalIndent(transcriptDump{Schema: "gormlin.transcript.dump.v1", StandingAgentID: t.StandingAgentID,
			ConversationID: t.ConversationID, HeadID: t.HeadID, Generation: t.Generation, MessageCount: count}, "", "  ")
		if err != nil {
			return err
		}
		return write(string(data[:len(data)-2]) + ",\n  \"messages\": [")
	}, func(m conversation.Message) error {
		separator := ",\n    "
		if first {
			first = false
			separator = "\n    "
		}
		data, err := json.MarshalIndent(dumpMessage{MessageID: m.MessageID, Generation: m.Generation, Role: m.Role, Content: m.Content, CreatedAt: m.CreatedAt}, "    ", "  ")
		if err != nil {
			return fmt.Errorf("encode transcript dump: %w", err)
		}
		if err := write(separator); err != nil {
			return err
		}
		return write(string(data))
	})
	if err != nil {
		return err
	}
	if !first {
		if err := write("\n  "); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(dumpRedaction{SecretsExcluded: false, BodiesIncluded: true,
		Notice: "Exact stored message bodies; no redaction applied. May contain secrets or sensitive information. Review before sharing."}, "  ", "  ")
	if err != nil {
		return err
	}
	return write("],\n  \"redaction\": " + string(raw) + "\n}\n")
}
