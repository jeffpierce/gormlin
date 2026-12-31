package message

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type budgetReader struct{}

func (budgetReader) Read(_ context.Context, ref objects.Ref) ([]byte, error) {
	return make([]byte, ref.Size), nil
}

func budgetBlock(kind seam.ContentBlockType, media string, size int64, digit string) seam.ContentBlock {
	digest := strings.Repeat(digit, 64)
	return seam.ContentBlock{Type: kind, URI: objectURIPrefix + digest[:2] + "/" + digest[2:4] + "/" + digest,
		Filename: "budget.pdf", MediaType: media, Size: size}
}

func TestAttachmentBudgetMixedAndNative(t *testing.T) {
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: budgetReader{}})
	t.Cleanup(authority.Close)
	adapter := &attachDocsResponsesRoute{Adapter: &anthropic.Adapter{}}
	pdf := budgetBlock(seam.ContentBlockDocument, "application/pdf", 20_000_000, "a")
	image := budgetBlock(seam.ContentBlockImage, "image/png", 3_000_000, "b")
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{pdf, image}}},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.Content{Blocks: []seam.ContentBlock{image}}}}}}
	got, _, err := authority.hydrateImages(context.Background(), adapter, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Command.Input.Blocks[0].Type != seam.ContentBlockText || !strings.Contains(got.Command.Input.Blocks[0].Text, "local delivery") {
		t.Fatal("mixed image and PDF request must deliver the PDF locally")
	}
	if len(got.Command.Input.Blocks[1].Data) == 0 || len(got.History.Entries[0].Input.Blocks[0].Data) == 0 {
		t.Fatal("both current and replayed images must remain hydrated")
	}
	req.History.Entries = nil
	req.Command.Input.Blocks = []seam.ContentBlock{pdf}
	got, _, err = authority.hydrateImages(context.Background(), adapter, req, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Command.Input.Blocks[0].Type != seam.ContentBlockDocument || len(got.Command.Input.Blocks[0].Data) == 0 {
		t.Fatal("a 20,000,000-byte PDF without images must remain native")
	}
}

func TestAttachmentBudgetSkipsOversizeCandidate(t *testing.T) {
	authority := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: budgetReader{}})
	t.Cleanup(authority.Close)
	adapter := &attachDocsResponsesRoute{Adapter: &anthropic.Adapter{}}
	small := budgetBlock(seam.ContentBlockDocument, "application/pdf", 100, "a")
	large := budgetBlock(seam.ContentBlockDocument, "application/pdf", 20_000_001, "b")
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{small, large}}}}
	got, err := authority.materializeAttachmentDocuments(context.Background(), adapter, req, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Command.Input.Blocks[0].Type != seam.ContentBlockDocument || got.Command.Input.Blocks[1].Type != seam.ContentBlockText {
		t.Fatal("an oversized newer PDF must not displace a smaller usable PDF")
	}
}

func TestAttachmentBudgetBoundsArchiveReplay(t *testing.T) {
	files := attachDocsFixtures(t, "archive-budget-marker")
	adapter := &attachDocsResponsesRoute{Adapter: &anthropic.Adapter{}}
	req := seam.DispatchRequest{}
	for i := 0; i < 5; i++ {
		req.History.Entries = append(req.History.Entries, seam.TranscriptEntry{Input: seam.Content{Blocks: []seam.ContentBlock{files.zip.block}}})
	}
	got, err := attachDocsAuthority(t, files.store).materializeAttachmentDocuments(context.Background(), adapter, req, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	previews, rendered := 0, 0
	for i, entry := range got.History.Entries {
		text := entry.Input.Blocks[0].Text
		if strings.Contains(text, "archive-budget-marker") {
			previews++
			rendered += len(text)
			if i < 2 {
				t.Fatal("older archives must be demoted before newer archives")
			}
		}
	}
	if previews != 3 || rendered > 1<<20 {
		t.Fatalf("previews=%d rendered=%d", previews, rendered)
	}
}
