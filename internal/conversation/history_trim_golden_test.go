package conversation

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

var updateTrimGolden = flag.Bool("update-trim-golden", false, "rewrite testdata/trim_legacy_teapot.golden.json from the real trimWorkingTurns output")

// legacyTeapotResult is a pre-id artifact tool result as the Go record encodes
// it: a Version with only a kind and no family, then the whole document as
// "content" (the 2026-11-30 teapot, bug 506). It is built from the real
// artifact.Document so the field order is the one history cuts into.
func legacyTeapotResult(t *testing.T) string {
	t.Helper()
	var svg strings.Builder
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 200" width="300" height="200">`)
	for i := 0; svg.Len() < 20<<10; i++ {
		fmt.Fprintf(&svg, `<path d="M%d 10 L%d 190" stroke="#%06x" stroke-width="1"/>`, i%300, (i*7)%300, (i*40503)&0xffffff)
	}
	svg.WriteString(`<text x="150" y="190">teapot</text></svg>`)
	doc := artifact.Document{
		Version: artifact.Version{
			Version: 1, Title: "Teapot", Kind: "svg",
			Digest: strings.Repeat("ab", 32), Size: int64(svg.Len()),
			Conversation: "conv-teapot", Author: "agent-teapot", Operation: "op-teapot",
		},
		Content: svg.String(),
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The frontend recovers a card from the 4 KiB head that history leaves of a cut
// legacy result (frontend/src/shell/artifactResultParse.ts recoverCut). This pins
// the real Go output, so a change to the cut, the marker or the field order
// shows up here instead of as a card that silently stops rendering.
func TestTrimWorkingTurnsLegacyTeapotGolden(t *testing.T) {
	text := legacyTeapotResult(t)
	if len(text) <= historyResultKeepBytes {
		t.Fatalf("fixture is %d bytes, must exceed %d to be cut", len(text), historyResultKeepBytes)
	}
	in := &seam.WorkingTurnSequence{Revision: 1, Turns: []seam.WorkingTurn{{
		Sequence: 1, Role: seam.WorkingTurnUser,
		Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &seam.ToolResult{
			ToolCallID: "call-teapot",
			Content:    seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: text}}},
		}}}},
	}}}
	out, cut := trimWorkingTurns(in)
	if cut != 1 {
		t.Fatalf("cut %d results, want 1", cut)
	}
	if in.Turns[0].Content.Blocks[0].ToolResult.Content.Blocks[0].Text != text {
		t.Fatal("trimWorkingTurns wrote into its shared input")
	}
	result := out.Turns[0].Content.Blocks[0].ToolResult
	head := result.Content.Blocks[0].Text
	if len(head) != historyResultPreviewBytes || head != text[:historyResultPreviewBytes] {
		t.Fatalf("head is %d bytes, want the first %d of the result", len(head), historyResultPreviewBytes)
	}
	for _, key := range []string{`"version":1`, `"kind":"svg"`, `"digest":"`, `"conversation":"conv-teapot"`} {
		if !strings.Contains(head, key) {
			t.Errorf("the 4 KiB head lost %s, so the card cannot be recovered", key)
		}
	}
	got, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join("testdata", "trim_legacy_teapot.golden.json")
	if *updateTrimGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("golden missing (go test ./internal/conversation -run TrimWorkingTurnsLegacyTeapotGolden -update-trim-golden): %v", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), got) {
		t.Fatalf("trimWorkingTurns output differs from %s (rerun with -update-trim-golden if the change is intended)\ngot:\n%.600s", golden, got)
	}
}
