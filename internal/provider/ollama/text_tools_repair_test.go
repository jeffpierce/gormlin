package ollama

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
	"testing"
)

// Exercise the production decoder publication and canonical assistant assembly
// with an in-memory sink only. No adapter, transport, tool runner or files exist.
func TestRepairTextToolsPreserveArgumentsAndOrder(t *testing.T) {
	call := `{"name":"t","arguments":{"text":"a</tool_call>b<tool_call>c"}}`
	for _, raw := range []string{call, "```json\n" + call + "\n</tool_call>\n```", "A<tool_call>" + call + "</tool_call>B<tool_call>" + call + "</tool_call>C"} {
		for _, width := range []int{1, 7, len(raw)} {
			d := decoder{sink: &ollamaTestSink{}, ids: map[seam.OpaqueID]bool{}, textTools: newTextToolFilter([]seam.ToolDefinition{{Name: "t"}})}
			for pos := 0; pos < len(raw); pos += width {
				if err := d.emitContent(raw[pos:min(pos+width, len(raw))]); err != nil {
					t.Fatal(err)
				}
			}
			if err := d.finishTextTools(); err != nil {
				t.Fatal(err)
			}
			d.flushText()
			var order strings.Builder
			for _, b := range d.assistant.Blocks {
				if b.ToolCall == nil {
					order.WriteString(b.Text)
					continue
				}
				order.WriteString("[call]")
				var args struct{ Text string }
				if err := json.Unmarshal(b.ToolCall.Arguments, &args); err != nil {
					t.Fatal(err)
				}
				if args.Text != "a</tool_call>b<tool_call>c" {
					t.Fatalf("arguments changed: %q", args.Text)
				}
			}
			want := "[call]"
			if strings.HasPrefix(raw, "A") {
				want = "A[call]B[call]C"
			}
			if order.String() != want {
				t.Fatalf("chunk=%d canonical order=%q want=%q", width, order.String(), want)
			}
			// JSON roundtrip is the canonical history persistence boundary.
			encoded, err := json.Marshal(d.assistant)
			if err != nil {
				t.Fatal(err)
			}
			var restored seam.Content
			if err = json.Unmarshal(encoded, &restored); err != nil || len(restored.Blocks) != len(d.assistant.Blocks) {
				t.Fatal("canonical history roundtrip failed")
			}
			builder := requestBuilder{calls: map[seam.OpaqueID]seam.ToolCall{}, textTools: true}
			if err := builder.turn("assistant", restored); err != nil {
				t.Fatal(err)
			}
			replay := builder.messages[0].Content
			if strings.HasPrefix(raw, "A") && (!strings.HasPrefix(replay, "A") || !strings.Contains(replay, "</tool_call>\nB\n<tool_call>") || !strings.HasSuffix(replay, "C")) {
				t.Fatalf("provider replay reordered: %q", replay)
			}
			t.Logf("chunk=%d canonical order=%s literal arguments retained through provider replay", width, order.String())
		}
	}
}
