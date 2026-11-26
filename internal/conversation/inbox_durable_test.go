package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Queued items come back after a restart in their original order, except the
// settled one. Open admission and raw message tails remain delivery-unknown.
// An edit replaces content.
func TestUnclaimedInboxItemsAfterRestart(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	transcriptFileRegistry.Lock()
	prior := transcriptFileRegistry.last
	transcriptFileRegistry.last = files
	transcriptFileRegistry.Unlock()
	t.Cleanup(func() {
		transcriptFileRegistry.Lock()
		transcriptFileRegistry.last = prior
		transcriptFileRegistry.Unlock()
	})
	const conv = "conv-inbox"
	now := time.Now().UTC()
	mk := func(id string, n int) seam.InboxItem {
		return seam.InboxItem{ItemID: seam.OpaqueID(id), ConversationID: conv, Origin: "operator", Content: seam.TextContent(id),
			State: "pending", ArrivalSequence: int64(n), CreatedAt: now.Add(time.Duration(n) * time.Second)}
	}
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		if err = appendInboxQueued(conv, mk(id, i+1)); err != nil {
			t.Fatal(err)
		}
	}
	edited := mk("e", 5)
	edited.Content = seam.TextContent("e edited")
	if err = appendInboxQueued(conv, edited); err != nil {
		t.Fatal(err)
	}
	if err = appendInboxSettled(conv, "b", "removed"); err != nil {
		t.Fatal(err)
	}
	accepted, _ := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: "op1"}, InboxItems: []seam.InboxItem{mk("c", 3)}})
	if _, err = files.AppendAdmission(ctx, conv, "op1", 1, accepted, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	msg := Message{MessageID: "m1", ConversationID: conv, Content: json.RawMessage(`{"blocks":[]}`), InboxItems: []seam.InboxItem{mk("a", 1)}}
	if _, _, err = files.AppendMessage(ctx, msg, 1, "user", "op2"); err != nil {
		t.Fatal(err)
	}
	fresh, err := NewTranscriptFiles(files.root)
	if err != nil {
		t.Fatal(err)
	}
	items, scanned, failed, err := fresh.UnclaimedInboxItems(ctx)
	if err != nil || failed != 0 || scanned != 1 || len(items) != 4 {
		t.Fatalf("items=%+v scanned=%d failed=%d err=%v", items, scanned, failed, err)
	}
	for _, item := range items {
		if item.State != seam.InboxStateFailed || item.Cause != "host_interrupted_delivery_unknown" {
			t.Fatalf("prior-process queue became executable without handoff proof: %+v", item)
		}
	}
	if items[0].ItemID != "a" || items[0].OperationID != "op2" ||
		items[1].ItemID != "c" || items[1].OperationID != "op1" || items[2].ItemID != "d" ||
		items[3].ItemID != "e" || items[3].Content.Blocks[0].Text != "e edited" || items[3].ConversationID != conv {
		t.Fatalf("restored items = %+v", items)
	}
}
