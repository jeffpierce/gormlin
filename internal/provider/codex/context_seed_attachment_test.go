package codex

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSeedDocumentHandlesOnlyForUserHistory(t *testing.T) {
	document := func(digit string) seam.Content {
		ref := objects.Ref{Digest: strings.Repeat(digit, 64), MediaType: "application/zip", Size: 51 << 20}
		store := objects.Store{Limit: objects.MaxAttachmentSize}
		return seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockDocument, Filename: "site.zip",
			MediaType: ref.MediaType, Size: ref.Size, URI: store.URI(ref)}}}
	}
	input, response := document("a"), document("b")
	working := document("c")
	working.Blocks = append(working.Blocks, seam.ContentBlock{Type: seam.ContentBlockToolResult,
		ToolResult: &seam.ToolResult{Content: document("d")}})
	req := seam.DispatchRequest{NativeThreadSeedPrepared: true, Command: seam.SendCommand{Input: seam.TextContent("next")},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{
			{Input: input, Response: &response},
			{WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
				{Role: seam.WorkingTurnUser, Content: working},
				{Role: seam.WorkingTurnAssistant, Content: document("e")},
			}}},
		}}}
	inputs, report, err := buildBoundedContextInputs(context.Background(), req, codexFrameBytes)
	if err != nil {
		t.Fatal(err)
	}
	text := inputs[0].Text
	if report.HistoryDocumentHandles != 2 || strings.Count(text, "attachment:") != 2 {
		t.Fatalf("expected only two user document handles: %s", text)
	}
	for _, digit := range []string{"a", "c"} {
		if !strings.Contains(text, "fs.read path attachment:"+strings.Repeat(digit, 64)) || strings.Contains(text, document(digit).Blocks[0].URI) {
			t.Fatalf("missing usable handle in place of the object URI: %s", text)
		}
	}
	if input.Blocks[0].Type != seam.ContentBlockDocument || working.Blocks[0].Type != seam.ContentBlockDocument {
		t.Fatal("seed projection rewrote saved documents")
	}
	req.NativeThreadSeedPrepared = false
	inputs, report, err = buildBoundedContextInputs(context.Background(), req, codexFrameBytes)
	if err != nil || report.HistoryDocumentHandles != 0 || len(inputs) != 1 || inputs[0].Text != "next" {
		t.Fatalf("resumed thread should get only current input: %v %v", inputs, err)
	}
}
