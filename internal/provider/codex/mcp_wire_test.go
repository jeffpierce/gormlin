package codex

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/mcpresult"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMCPCompactReply(t *testing.T) {
	mapper := mcpresult.Mapper{Objects: objects.Store{Root: t.TempDir()}}
	for _, kind := range []string{"text", "opaque"} {
		mapped, err := mapper.Map(context.Background(), seam.MCPCallResult{Server: "demo", Tool: "lookup", Result: json.RawMessage(`{"content":[{"type":"` + kind + `","text":"ok"}],"_meta":{"io.modelcontextprotocol/serverInfo":"reserved"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		r := *mapped.Canonical
		reply, err := mcpHostToolResult(context.Background(), slog.Default(), "call", "demo", &hostCallCompletion{canonical: r, provider: r})
		if err != nil {
			t.Fatal(err)
		}
		seed := projectUnsupportedContextBlocks(seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &r}}}, nil)
		want := 0
		if kind == "opaque" {
			want = 1
		}
		for _, v := range []any{reply, seed} {
			wire, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			text := string(wire)
			if strings.Contains(text, "reserved") || strings.Count(text, r.OriginalResult.URI) != want || strings.Count(text, "Read more with mcp.read_result") != want {
				t.Errorf("%s %T: redundant or missing result details", kind, v)
			}
		}
	}
}
