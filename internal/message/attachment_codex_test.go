package message

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCodexAttachmentFrameBudget(t *testing.T) {
	files := attachDocsFixtures(t, "codex-preview-marker")
	large := attachDocsPut(t, files.store, "escaped.txt", "text/plain", bytes.Repeat([]byte("<"), 1_500_000))
	a := attachDocsAuthority(t, files.store)
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{
		files.text.block, files.zip.block, large.block,
	}}}, NativeThreadSeedPrepared: true, History: seam.Transcript{Entries: []seam.TranscriptEntry{
		{Input: seam.Content{Blocks: []seam.ContentBlock{files.zip.block}}},
	}}}
	for _, adapter := range []seam.ProviderAdapter{&codex.Adapter{}, &codex.FactoryAdapter{}, &codex.ManagedAdapter{}} {
		got, _, err := a.hydrateImages(context.Background(), adapter, req, false)
		if err != nil {
			t.Fatal(err)
		}
		blocks := got.Command.Input.Blocks
		files.requireNote(t, blocks[2], large, "budget", "fs.read")
		files.requireNote(t, blocks[1], files.zip, files.marker)
		attachDocsRequireText(t, blocks[0], files.text, string(files.text.data))
		if got.History.Entries[0].Input.Blocks[0].Type != seam.ContentBlockDocument {
			t.Fatalf("%T expanded a history attachment", adapter)
		}
	}
}

func TestCodexPreviewSharesEscapedFrameWithImages(t *testing.T) {
	files := attachDocsFixtures(t, "codex-preview-marker")
	a := attachDocsAuthority(t, files.store)
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{files.zip.block}}}}
	// After base64 and headroom, about 1.7 MB is left: enough for a preview
	// escaped once, not enough when its JSON is carried inside another string.
	got, err := a.materializeAttachmentDocuments(context.Background(), &codex.ManagedAdapter{}, req, 3_400_000, 1)
	if err != nil {
		t.Fatal(err)
	}
	block := got.Command.Input.Blocks[0]
	files.requireNote(t, block, files.zip, "budget", "fs.read")
	if strings.Contains(block.Text, files.marker) {
		t.Fatal("over-budget ZIP preview sent alongside images")
	}
}
