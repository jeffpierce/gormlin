package conversation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The packaged wave1 transcript failed to reopen because both roles had the
// same timestamp and the assistant's random ID sorted first. Preserve every
// row, but reconstruct the committed pair by its causal role order.
func TestTranscriptEqualTimestampsPreservePairAfterReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "conversation.db")
	l, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.Migrate(ctx); err != nil {
		l.Close()
		t.Fatal(err)
	}
	standing, err := EnsureStandingMain(ctx, l, nil)
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	ts := time.Date(2026, 9, 18, 5, 24, 13, 685572000, time.UTC)
	user := seam.TextContent("Remember COBALT-9136-FERN")
	assistant := seam.TextContent("SAVED")
	userJSON, _ := json.Marshal(user)
	assistantJSON, _ := json.Marshal(assistant)
	_, err = CommitCompleted(ctx, l, nil, CommitRequest{
		ConversationID: standing.ConversationID, ExpectedGeneration: standing.Generation,
		OperationID: "order-operation", CommandID: "order-command", ReceiptID: "order-receipt",
		UserMessage:      Message{MessageID: "z-user", Content: userJSON, CreatedAt: ts},
		AssistantMessage: Message{MessageID: "a-assistant", Content: assistantJSON, CreatedAt: ts},
		Receipt:          json.RawMessage(`{}`),
	})
	if err != nil {
		l.Close()
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	transcript, err := NewStore(l, nil).LoadTranscript(ctx, seam.OpaqueID(standing.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript.Entries) != 1 {
		t.Fatalf("entries=%d, want one complete pair", len(transcript.Entries))
	}
	entry := transcript.Entries[0]
	if entry.AcceptedAt != nil {
		t.Fatalf("legacy row without a dispatch intent gained accepted_at=%s", entry.AcceptedAt.Format(time.RFC3339Nano))
	}
	if entry.MessageID != "z-user" || entry.Input.Blocks[0].Text != user.Blocks[0].Text ||
		entry.Response == nil || entry.Response.Blocks[0].Text != assistant.Blocks[0].Text {
		t.Fatal("reopened transcript did not retain the ordered original user/assistant pair")
	}
}
