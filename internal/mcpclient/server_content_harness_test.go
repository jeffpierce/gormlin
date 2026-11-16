package mcpclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/mcpresult"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/mcpgateway"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The server's texts. Each long one puts a multi-byte character across a page
// bound somewhere, and each holds a marker word that must never reach a log.
var (
	shortInstructions = "Search before you fetch. MARKSHORT"
	longInstructions  = strings.Repeat("a", mcpgateway.InstructionsFirstPageBytes-1) + "é" +
		strings.Repeat("Ünïcødé € 😀 MARKINSTR ", 9000)
	largeResource = strings.Repeat("résumé — 日本語 😀 MARKRESOURCE\n", 7000)
	largePrompt   = strings.Repeat("handbook ✓ 中文 MARKPROMPT ", 9000)
	imageBytes    = []byte("\x89PNG\r\n\x1a\nnot really an image")
	markers       = []string{"MARKSHORT", "MARKINSTR", "MARKRESOURCE", "MARKPROMPT", "MARKSMALL", "MARKMEMO", "Hello, Ada", "file:///", "memo:///"}
)

func handbook() *mcp.GetPromptResult {
	return &mcp.GetPromptResult{Description: "The team handbook", Messages: []*mcp.PromptMessage{
		{Role: "user", Content: &mcp.TextContent{Text: largePrompt}},
		{Role: "assistant", Content: &mcp.ImageContent{Data: imageBytes, MIMEType: "image/png"}},
		{Role: "user", Content: &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{URI: "file:///notes/small.txt", MIMEType: "text/plain", Text: "MARKSMALL"}}},
	}}
}

func textResource(text string) mcp.ResourceHandler {
	return func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, Text: text}}}, nil
	}
}

// contentServer is a fake server with one tool and, when offers is set, two
// prompts (one with a required argument, one large with an image), three
// resources (small text, large text, binary) and one resource template. Its
// lists are served one entry per page, so the client follows the cursor.
func contentServer(version, instructions string, offers bool) fakeServerSetup {
	return fakeServerSetup{versions: []string{version}, options: &mcp.ServerOptions{Instructions: instructions, PageSize: 1}, tools: func(server *mcp.Server) {
		mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo"}}}, nil, nil
		})
		if !offers {
			return
		}
		server.AddPrompt(&mcp.Prompt{Name: "greet", Title: "Greeting", Description: "Greets someone",
			Arguments: []*mcp.PromptArgument{{Name: "name", Description: "who", Required: true}, {Name: "tone"}}},
			func(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
				return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "Hello, " + req.Params.Arguments["name"]}}}}, nil
			})
		server.AddPrompt(&mcp.Prompt{Name: "handbook"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) { return handbook(), nil })
		server.AddResource(&mcp.Resource{URI: "file:///notes/small.txt", Name: "small", MIMEType: "text/plain"}, textResource("MARKSMALL"))
		server.AddResource(&mcp.Resource{URI: "file:///notes/large.md", Name: "large", MIMEType: "text/markdown", Size: int64(len(largeResource))}, textResource(largeResource))
		server.AddResource(&mcp.Resource{URI: "file:///notes/logo.png", Name: "logo", MIMEType: "image/png"},
			func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "image/png", Blob: imageBytes}}}, nil
			})
		server.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: "memo:///{name}", Name: "memo", Description: "A memo by name"},
			func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
				return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, Text: "MARKMEMO " + req.Params.URI}}}, nil
			})
	}}
}

// modelSide drives the model-facing mcp tool over the harness's real manager,
// with the real result mapper attaching media.
type modelSide struct {
	t       *testing.T
	h       *harness
	handler tools.RichHandler
	ctx     context.Context
}

func newModelSide(t *testing.T, h *harness) *modelSide {
	mapper := mcpresult.Mapper{Objects: objects.Store{Root: t.TempDir()}}
	return &modelSide{t: t, h: h, handler: mcpgateway.Handler(mcpgateway.Deps{Gateway: h.manager, MapResult: mapper.Map, ReadResult: mapper.Read}),
		ctx: callContext(context.Background(), "conversation-1", "operation-1", "tool-call-1", "")}
}

func (m *modelSide) run(args map[string]any) (tools.ToolResult, error) {
	raw, _ := json.Marshal(args)
	return m.handler(m.ctx, tools.ToolCall{ID: "tool-call-1", Arguments: raw})
}

// read runs one action and decodes the reply the model reads first.
func (m *modelSide) read(args map[string]any, out any) tools.ToolResult {
	m.t.Helper()
	result, err := m.run(args)
	if err != nil {
		m.t.Fatalf("%v: %v", args, err)
	}
	if err := json.NewDecoder(strings.NewReader(result.Content)).Decode(out); err != nil {
		m.t.Fatalf("%v: reply is not JSON: %v", args, err)
	}
	return result
}

// refused runs an action that must fail and returns its plain message.
func (m *modelSide) refused(args map[string]any) string {
	m.t.Helper()
	if _, err := m.run(args); err != nil {
		return err.Error()
	}
	m.t.Fatalf("%v was not refused", args)
	return ""
}

// pageAll reads a text from offset 0 to its end, one page per call, and checks
// each page starts where the last one said and is whole characters.
func (m *modelSide) pageAll(args map[string]any, maxBytes int) (string, int) {
	m.t.Helper()
	var text strings.Builder
	offset, pages := 0, 0
	for {
		next := map[string]any{"offset_bytes": offset}
		if maxBytes > 0 {
			next["max_bytes"] = maxBytes
		}
		for key, value := range args {
			next[key] = value
		}
		var page seam.MCPContentPage
		m.read(next, &page)
		pages++
		if page.OffsetBytes != offset || !utf8.ValidString(page.Text) || page.ReturnedBytes != len(page.Text) {
			m.t.Fatalf("page %d at %d: offset %d, %d bytes, valid=%v", pages, offset, page.OffsetBytes, page.ReturnedBytes, utf8.ValidString(page.Text))
		}
		text.WriteString(page.Text)
		if page.Complete {
			if page.NextOffset != nil || page.ReadMore != "" {
				m.t.Fatalf("last page still points on: %+v", page.MCPTextRange)
			}
			return text.String(), pages
		}
		if page.NextOffset == nil || *page.NextOffset <= offset || page.ReadMore == "" {
			m.t.Fatalf("page %d has no way on: %+v", pages, page.MCPTextRange)
		}
		offset = *page.NextOffset
	}
}

// contentReceipts copies this round's receipts into the test output.
func (h *harness) contentReceipts() {
	for _, words := range [][]string{{"mcp client server offers"}, {"server content read"}, {"server list refresh observed"}, {"connected with stale list"}} {
		for _, line := range h.log.lines(words...) {
			h.t.Log(line)
		}
	}
}

// noTextInLogs fails when any server text, prompt answer or uri reached a log.
func (h *harness) noTextInLogs() {
	h.t.Helper()
	for _, marker := range markers {
		if lines := h.log.lines(marker); len(lines) > 0 {
			h.t.Fatalf("%q reached the log: %s", marker, lines[0])
		}
	}
}
