package message

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/provider/anthropic"
	"github.com/jeffpierce/gormlin/internal/provider/codex"
	"github.com/jeffpierce/gormlin/internal/provider/gemini"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAttachmentWireEscapes(t *testing.T) {
	text := "ordinary 日本語\uFFFD\xff\b\f\n\r\t\x00\x1f<>\"\\&\u2028\u2029"
	for _, nested := range []bool{false, true} {
		wire := attachmentWire{nested: nested}
		raw, err := json.Marshal(text)
		if err != nil {
			t.Fatal(err)
		}
		if nested {
			raw, err = json.Marshal(string(raw[1 : len(raw)-1]))
			if err != nil {
				t.Fatal(err)
			}
		}
		if got, want := wire.text(text), int64(len(raw)-2); got != want {
			t.Fatalf("nested=%t: measured %d bytes, encoded %d", nested, got, want)
		}
	}
}

func TestAttachmentWirePromptAndImageDemotePDF(t *testing.T) {
	a := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: budgetReader{}})
	t.Cleanup(a.Close)
	pdf := budgetBlock(seam.ContentBlockDocument, "application/pdf", 20_000_000, "a")
	image := budgetBlock(seam.ContentBlockImage, "image/png", 2_400_000, "b")
	input := seam.TextContent(strings.Repeat("<", 400_000))
	input.Blocks = append(input.Blocks, image, pdf)
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: input}}
	got, _, err := a.hydrateImages(context.Background(), &anthropic.Adapter{}, req, false)
	if err != nil {
		t.Fatal(err)
	}
	blocks := got.Command.Input.Blocks
	if blocks[0].Text != input.Blocks[0].Text || len(blocks[1].Data) == 0 || !strings.Contains(blocks[2].Text, "budget") {
		t.Fatal("escaped prompt and hydrated PNG must keep the PDF out of the 32 MB body")
	}
}

func TestAttachmentWireWorkingTurnsAndTools(t *testing.T) {
	// Together five 480 kB strings exhaust the room beside the PDF and PNG.
	// The legacy command and history pair are not sent alongside working turns.
	part := strings.Repeat("<", 80_000)
	turn := seam.WorkingTurn{Role: seam.WorkingTurnUser, Content: seam.TextContent(part)}
	result := seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{Content: seam.TextContent(part)}}
	working := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{turn}}
	req := seam.DispatchRequest{
		AgentDefinition: &seam.StandingAgentDefinition{Instructions: part},
		HostTools:       &seam.HostToolControl{Definitions: []seam.ToolDefinition{{Name: "check", Description: part}}},
		History:         seam.Transcript{Entries: []seam.TranscriptEntry{{WorkingTurns: working, Input: seam.TextContent(part)}}},
		Command:         seam.SendCommand{Input: seam.TextContent(part)},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{turn,
			{Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{result}}}}},
	}
	wire := attachmentWire{}
	got := wire.prompt(context.Background(), req) - wire.prompt(context.Background(), seam.DispatchRequest{})
	// Wrappers include the operating prompt and standing-agent framing the
	// definition rides in, about 17 kB; a sixth string would add 480 kB.
	if got < 2_400_000 || got >= 2_430_000 {
		t.Fatalf("prompt reserved %d additional bytes; want five escaped strings plus wrappers", got)
	}
}

func TestAttachmentWireOrdinaryText(t *testing.T) {
	for _, tc := range []struct {
		adapter seam.ProviderAdapter
		size    int
	}{
		{&gemini.Adapter{}, 6_000_000},
		{&codex.ManagedAdapter{}, 1_500_000},
	} {
		store := objects.Store{Root: t.TempDir()}
		name := strings.Repeat("n", 251) + ".txt"
		file := attachDocsPut(t, store, name, "text/plain", bytes.Repeat([]byte("x"), tc.size))
		req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{file.block}}}}
		got, _, err := attachDocsAuthority(t, store).hydrateImages(context.Background(), tc.adapter, req, false)
		if err != nil {
			t.Fatal(err)
		}
		block := got.Command.Input.Blocks[0]
		if block.Type != seam.ContentBlockText || !strings.Contains(block.Text, string(file.data)) || strings.Count(block.Text, name) != 2 {
			t.Fatalf("%T lost ordinary text bytes or truncated the basename", tc.adapter)
		}
	}
}

type escapedReplayReader struct {
	data []byte
	read int64
}

func (r *escapedReplayReader) Read(_ context.Context, ref objects.Ref) ([]byte, error) {
	r.read += ref.Size
	return r.data, nil
}

func TestAttachmentWireBoundsRejectedTextReplay(t *testing.T) {
	var logs bytes.Buffer
	r := &escapedReplayReader{data: bytes.Repeat([]byte("<"), 1_500_000)}
	a := New(Config{Store: newFakeStore(), Classifier: fakeClassifier{}, ImageObjects: r,
		Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	t.Cleanup(a.Close)
	file := budgetBlock(seam.ContentBlockDocument, "text/plain", int64(len(r.data)), "c")
	file.Filename = "escaped.txt"
	req := seam.DispatchRequest{}
	for range 20 {
		req.History.Entries = append(req.History.Entries, seam.TranscriptEntry{Input: seam.Content{Blocks: []seam.ContentBlock{file}}})
	}
	got, err := a.materializeAttachmentDocuments(context.Background(), &codex.Adapter{}, req, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range got.History.Entries {
		if !strings.Contains(e.Input.Blocks[0].Text, "budget") {
			t.Fatal("sent oversized escaped text")
		}
	}
	if r.read == 0 || r.read > attachmentInlineBudget || strings.Contains(logs.String(), "text_verbatim") {
		t.Fatalf("over-budget text reads or incorrect receipt: read %d bytes; %s", r.read, logs.String())
	}
}

func TestAttachmentWireNativeSeedBudget(t *testing.T) {
	file := budgetBlock(seam.ContentBlockDocument, "text/plain", 1_500_000, "d")
	req := seam.DispatchRequest{NativeThreadSeedPrepared: true,
		Command: seam.SendCommand{Input: seam.Content{Blocks: []seam.ContentBlock{file}}},
		History: seam.Transcript{Entries: []seam.TranscriptEntry{{Input: seam.TextContent(strings.Repeat("<", 700_000))}}}}
	// History is detached before the current input's media are hydrated.
	ctx := withAttachmentSeedBudget(context.Background(), req)
	req.History.Entries = nil
	wire := attachmentWire{nested: true}
	extra := wire.prompt(ctx, req) - wire.prompt(context.Background(), req)
	if extra < 4_900_000 || extra >= 4_901_000 {
		t.Fatalf("reserved %d bytes for the carried rows; want escaped inner and outer JSON", extra)
	}
}
