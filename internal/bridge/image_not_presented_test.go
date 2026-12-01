package bridge

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestImageNotPresentedReportQueuesOneHostNote(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("flush jobs: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close homes: %v", err)
		}
	})
	store := conversation.NewStore(h, nil)
	if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint, err := store.OpenEndpoint(ctx, "image-not-presented-bridge-test")
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.NewConversation(ctx, seam.NewConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}, Title: "image failure receipt",
	})
	if err != nil {
		t.Fatal(err)
	}
	conversationID := created.Conversation.ConversationID
	page, lanes := &fakePageChannel{}, NewLanes(nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	deps := Deps{Endpoint: &endpoint, Conversations: store, SurfaceKind: "phone", Lanes: lanes, Log: slog.New(slog.DiscardHandler),
		ImageNotPresented: func(ctx context.Context, coordinate seam.AttachmentCoordinate, note, digest, cause string) (string, error) {
			return message.QueueImagePresentationNotice(ctx, store, coordinate, note, digest, cause)
		}}
	Attach(page, deps)
	digest := strings.Repeat("a", 64)
	for i, id := range []string{"image-failure-1", "image-failure-2"} {
		page.invoke("command", rawEnvelope(t, SchemaUIEvent, id, map[string]any{"level": "warn", "event": "chat.image.not_presented",
			"surface": "chat", "conversation_id": string(conversationID), "cause": "The image could not be decoded.", "fields": map[string]any{
				"object_digest": digest, "size_bytes": 42, "source": "child_result", "surface_kind": "desktop"}}))
		waitForPosts(t, page, i+1)
		ack, ok := page.snapshot()[i].payload.(outboundPayload)
		if !ok {
			t.Fatalf("image report ack %d = %#v", i, page.snapshot()[i].payload)
		}
		body, ok := ack.Inner.(seam.UIEventAck)
		want := "queued"
		if i == 1 {
			want = "already"
		}
		if !ok || body.HostNoteQueued != want {
			t.Fatalf("image report ack %d = %+v, want host_note_queued=%q", i, body, want)
		}
	}
	coord, err := store.CurrentSendAttachment(ctx, endpoint, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.ListInbox(ctx, coord)
	if err != nil || len(items) != 1 {
		t.Fatalf("queued host inbox items = %d err=%v, want one", len(items), err)
	}
	content := seam.InboxContent(items)
	if len(content.Blocks) != 1 || !strings.Contains(content.Blocks[0].Text, "image aaaaaaaaaaaa") ||
		!strings.Contains(content.Blocks[0].Text, "child_result") || !strings.Contains(content.Blocks[0].Text, "The image could not be decoded.") ||
		!strings.Contains(content.Blocks[0].Text, "on phone") || !content.Blocks[0].HostPromptMetadata {
		t.Fatalf("next-turn host content = %+v", content)
	}
}

func TestImageNotPresentedIgnoresPageSurfaceKind(t *testing.T) {
	event := seam.UIEvent{Level: seam.UIEventWarn, Event: "chat.image.not_presented", Surface: seam.UISurfaceChat,
		ConversationID: "conversation", Cause: "decode failed", Fields: map[string]seam.UIEventValue{
			"object_digest": strings.Repeat("a", 64), "source": "tool", "surface_kind": "phone"}}
	report, ok := imageNotPresentedReport(event)
	if !ok || report.source != "tool" {
		t.Fatalf("report = %+v, valid=%v", report, ok)
	}
	if got := trustedSurfaceKind(""); got != "desktop" {
		t.Fatalf("desktop surface = %q", got)
	}
	if got := trustedSurfaceKind("phone"); got != "phone" {
		t.Fatalf("phone surface = %q", got)
	}
}

func TestImageWarningIsOncePerDigestAndCauseForProcessLifetime(t *testing.T) {
	report := imageNotPresented{digest: strings.Repeat("b", 64), cause: "Image was truncated."}
	if !firstImageWarning(report) || firstImageWarning(report) {
		t.Fatal("same image failure should WARN once and then be eligible only for DEBUG")
	}
	if !firstImageWarning(imageNotPresented{digest: report.digest, cause: "Saved image digest did not match."}) {
		t.Fatal("a distinct cause for the same image should get its own first warning")
	}
}
