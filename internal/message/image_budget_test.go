package message

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// toolImagesAsTextAdapter declares the OpenAI shape: user images are sent,
// tool-result images reach the model only as text references.
type toolImagesAsTextAdapter struct{ *fakeAdapter }

func (*toolImagesAsTextAdapter) SupportsImageInput() bool                              { return true }
func (*toolImagesAsTextAdapter) DeliversToolResultImagesFor(seam.DispatchRequest) bool { return false }

// Protects the stuck-conversation failure: a replay past the request image
// limit keeps the most recent images, never counts images the route does not
// send, leaves canonical content untouched, and refuses only a newest message
// that alone exceeds the limit, never a batch of messages that each fit.
func TestHydrateImagesKeepsMostRecentReplayWithinRequestLimit(t *testing.T) {
	store, _, data, image := imageFixture(t)
	var history []seam.TranscriptEntry
	for i := 0; i < 40; i++ {
		screenshot := &seam.ToolResult{ToolCallID: "call", Content: seam.Content{Blocks: []seam.ContentBlock{image}}}
		history = append(history, seam.TranscriptEntry{Input: seam.Content{Blocks: []seam.ContentBlock{
			{Type: seam.ContentBlockText, Text: fmt.Sprint(i)}, image,
			{Type: seam.ContentBlockToolResult, ToolResult: screenshot},
		}}})
	}
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{image}}},
		History: seam.Transcript{Entries: history}}
	before := imageWireJSON(t, req)
	a := &Authority{imageObjects: store, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	got, _, err := a.hydrateImages(context.Background(), &toolImagesAsTextAdapter{}, req, false)
	if err != nil {
		t.Fatalf("replay past the image limit was refused: %v", err)
	}
	assertHydratedImage(t, got.Command.Input.Blocks[0], image, data)
	// One current image plus the 31 most recent replayed images fill 32.
	for i, entry := range got.History.Entries {
		kept := entry.Input.Blocks[1]
		if i < 9 && (kept.Type != seam.ContentBlockText || kept.Text != "\n[earlier image omitted: request image limit; filename saved.png]\n") {
			t.Fatalf("entry %d image was not replaced by the placeholder: %+v", i, kept)
		}
		if i >= 9 {
			assertHydratedImage(t, kept, image, data)
		}
		tool := entry.Input.Blocks[2].ToolResult.Content.Blocks[0]
		if tool.Type != seam.ContentBlockText || !strings.Contains(tool.Text, "was not attached as media") {
			t.Fatalf("entry %d tool image was counted or sent as media: %+v", i, tool)
		}
	}
	if !bytes.Equal(before, imageWireJSON(t, req)) {
		t.Fatal("replay trimming changed canonical content")
	}

	// Two queued messages of 20 images each merge into one input: the newest
	// message is sent whole and the earlier one is trimmed with the replay.
	images := func(n int) seam.Content {
		var blocks []seam.ContentBlock
		for i := 0; i < n; i++ {
			blocks = append(blocks, image)
		}
		return seam.Content{Blocks: blocks}
	}
	batch := []seam.InboxItem{{ItemID: "first", Origin: "operator", Content: images(20)},
		{ItemID: "second", Origin: "operator", Content: images(20)}}
	req.Command.InboxBatch, req.Command.Input = batch, seam.InboxContent(batch)
	if err := validateImageInput(req.Command); err != nil {
		t.Fatalf("a batch of messages that each fit was refused at admission: %v", err)
	}
	got, report, err := a.hydrateImages(context.Background(), &toolImagesAsTextAdapter{}, req, false)
	if err != nil {
		t.Fatalf("a batch of messages that each fit was refused at dispatch: %v", err)
	}
	for i, block := range got.Command.Input.Blocks {
		if omitted := block.Type == seam.ContentBlockText; omitted != (i < 8) {
			t.Fatalf("merged input block %d omitted=%v; want only the earlier message's oldest 8 omitted", i, omitted)
		}
	}
	if report.deferred || got.History.Entries[39].Input.Blocks[1].Type != seam.ContentBlockText {
		t.Fatal("history beside a full current turn was not trimmed and reported")
	}

	req.Command.InboxBatch, req.Command.Input = nil, images(33)
	_, _, err = a.hydrateImages(context.Background(), &toolImagesAsTextAdapter{}, req, false)
	var refusal *imageRefusal
	if !errors.As(err, &refusal) || refusal.DispatchCause().Reason != reasonImageAttachmentLimit {
		t.Fatalf("newest message over the limit = %v; want named image_attachment_limit refusal", err)
	}
}
