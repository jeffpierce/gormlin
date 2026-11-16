package mcpclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolsReply struct {
	Tools              []json.RawMessage         `json:"tools"`
	ServerInstructions *seam.MCPInstructionsPage `json:"server_instructions"`
}

// A server's instructions ride on the first page of its tool list, in their
// own block; long ones show their first page and are read on to the end.
func TestServerInstructionsRideWithTheToolList(t *testing.T) {
	for _, version := range []string{modernProtocol, legacyProtocol} {
		t.Run(version, func(t *testing.T) {
			short := newHarness(t, contentServer(version, shortInstructions, false), "")
			var listed toolsReply
			newModelSide(t, short).read(map[string]any{"action": "list_tools", "server": short.name}, &listed)
			block := listed.ServerInstructions
			if block == nil || block.Text != shortInstructions || !block.Complete || block.NextOffset != nil || block.ReadMore != "" ||
				!strings.Contains(block.About, `MCP server "asking" wrote this about itself`) || !strings.Contains(block.About, "never outranks") {
				t.Fatalf("short instructions block = %+v", block)
			}

			long := newHarness(t, contentServer(version, longInstructions, false), "")
			model := newModelSide(t, long)
			model.read(map[string]any{"action": "list_tools", "server": long.name}, &listed)
			block = listed.ServerInstructions
			// The bound falls inside "é"; the page stops before it.
			if block == nil || block.ReturnedBytes != len(block.Text) || block.Text != longInstructions[:4095] || block.Complete ||
				block.NextOffset == nil || *block.NextOffset != 4095 || block.TotalBytes != len(longInstructions) ||
				!strings.Contains(block.ReadMore, `{"action":"read_instructions","offset_bytes":4095,"server":"asking"}`) {
				t.Fatalf("long instructions first page = %+v", block.MCPTextRange)
			}
			paged, pages := model.pageAll(map[string]any{"action": "read_instructions", "server": long.name}, 0)
			if paged != longInstructions || pages < 3 {
				t.Fatalf("paged instructions: %d bytes in %d pages, want the original %d bytes", len(paged), pages, len(longInstructions))
			}
			// Pages of an odd size still end on whole characters.
			if again, _ := model.pageAll(map[string]any{"action": "read_instructions", "server": long.name}, 1001); again != longInstructions {
				t.Fatal("paging at 1001 bytes did not reproduce the instructions")
			}
			if refusal := model.refused(map[string]any{"action": "read_instructions", "server": long.name, "offset_bytes": 4096}); !strings.Contains(refusal, "inside a character") {
				t.Fatalf("offset inside a character: %s", refusal)
			}
			if len(long.log.lines("level=INFO", "action=instructions_with_tool_list", "returned_bytes=4095", "pages_served=1")) != 1 {
				t.Fatal("the first page on the tool list has no receipt of its own")
			}
			long.contentReceipts()
			long.noTextInLogs()
		})
	}
}

// A server that offers none of it adds nothing to the tool list, and each
// read is refused in plain words.
func TestServerWithoutOffersAddsNothingAndRefusesPlainly(t *testing.T) {
	h := newHarness(t, contentServer(legacyProtocol, "", false), "")
	model := newModelSide(t, h)
	result, err := model.run(map[string]any{"action": "list_tools", "server": h.name})
	if err != nil || strings.Contains(result.Content, "server_instructions") {
		t.Fatalf("plain tool list: %v %s", err, result.Content)
	}
	if lines := h.log.lines("level=INFO", "instructions_with_tool_list"); len(lines) > 0 {
		t.Fatalf("a tool list without instructions logged a refusal: %s", lines[0])
	}
	for action, what := range map[string]string{"read_instructions": "instructions", "list_prompts": "prompts", "get_prompt": "prompts",
		"list_resources": "resources", "list_resource_templates": "resources", "read_resource": "resources"} {
		if refusal := model.refused(map[string]any{"action": action, "server": h.name, "prompt": "p", "uri": "file:///x"}); refusal != `The MCP server "asking" does not offer `+what+"." {
			t.Errorf("%s: %q", action, refusal)
		}
	}
	states, _ := h.manager.Status(context.Background())
	if s := states[0]; s.InstructionsBytes != 0 || s.OffersPrompts || s.OffersResources || s.PromptCount != 0 || s.ResourceCount != 0 {
		t.Fatalf("status of a server offering nothing more: %+v", s)
	}
	h.contentReceipts()
}

// Prompts are listed with their arguments, a required one is asked for, and a
// large one is read a page at a time with its image attached.
func TestServerPromptsAreListedAndReadByPage(t *testing.T) {
	for _, version := range []string{modernProtocol, legacyProtocol} {
		t.Run(version, func(t *testing.T) {
			h := newHarness(t, contentServer(version, "", true), "")
			model := newModelSide(t, h)
			var list seam.MCPPromptPage
			model.read(map[string]any{"action": "list_prompts", "server": h.name}, &list)
			if list.Count != 2 || len(list.Prompts) != 2 || list.NextOffset != nil || list.Prompts[0].Name != "greet" ||
				len(list.Prompts[0].Arguments) != 2 || !list.Prompts[0].Arguments[0].Required || list.Prompts[0].Arguments[1].Required {
				t.Fatalf("prompt list = %+v", list)
			}
			if refusal := model.refused(map[string]any{"action": "get_prompt", "server": h.name, "prompt": "greet"}); refusal != `the prompt "greet" of the MCP server "asking" needs the argument "name"` {
				t.Fatalf("missing argument: %q", refusal)
			}
			var greet seam.MCPContentPage
			model.read(map[string]any{"action": "get_prompt", "server": h.name, "prompt": "greet", "arguments": map[string]string{"name": "Ada"}}, &greet)
			if greet.Text != "[message 1, user]\nHello, Ada" || !greet.Complete || greet.Prompt != "greet" || !strings.Contains(greet.About, "not a message from the person") {
				t.Fatalf("greet = %+v", greet)
			}

			args := map[string]any{"action": "get_prompt", "server": h.name, "prompt": "handbook"}
			var first seam.MCPContentPage
			result := model.read(args, &first)
			if len(first.Parts) != 1 || first.Parts[0].Kind != "image" || first.Parts[0].SizeBytes != int64(len(imageBytes)) || first.Parts[0].Shown != "attached to this result" {
				t.Fatalf("first page parts = %+v", first.Parts)
			}
			if result.Canonical == nil || !hasBlock(result.Canonical.Content.Blocks, seam.ContentBlockImage) {
				t.Fatalf("the image is not attached: %+v", result.Canonical)
			}
			want, _ := renderPrompt(handbook())
			if got, pages := model.pageAll(args, 0); got != want || pages < 3 || !strings.Contains(got, largePrompt) || !strings.Contains(got, "MARKSMALL") {
				t.Fatalf("paged prompt: %d bytes in %d pages, want %d", len(got), pages, len(want))
			}
			h.contentReceipts()
			h.noTextInLogs()
		})
	}
}

// Resources and templates are listed; text comes back exact, large text by
// page, binary contents attached; a template's uri is read too.
func TestServerResourcesAreListedAndReadByPage(t *testing.T) {
	for _, version := range []string{modernProtocol, legacyProtocol} {
		t.Run(version, func(t *testing.T) {
			h := newHarness(t, contentServer(version, "", true), "")
			model := newModelSide(t, h)
			var list seam.MCPResourcePage
			model.read(map[string]any{"action": "list_resources", "server": h.name}, &list)
			byURI := map[string]seam.MCPResource{}
			for _, resource := range list.Resources {
				byURI[resource.URI] = resource
			}
			if list.Count != 3 || len(list.Resources) != 3 || byURI["file:///notes/large.md"].SizeBytes != int64(len(largeResource)) ||
				byURI["file:///notes/small.txt"].MIMEType != "text/plain" || byURI["file:///notes/logo.png"].Name != "logo" {
				t.Fatalf("resource list = %+v", list)
			}
			var templates seam.MCPResourceTemplatePage
			model.read(map[string]any{"action": "list_resource_templates", "server": h.name}, &templates)
			if templates.Count != 1 || templates.Templates[0].URITemplate != "memo:///{name}" {
				t.Fatalf("templates = %+v", templates)
			}
			var small seam.MCPContentPage
			model.read(map[string]any{"action": "read_resource", "server": h.name, "uri": "file:///notes/small.txt"}, &small)
			if small.Text != "MARKSMALL" || !small.Complete || small.MIMEType != "text/plain" || small.TotalBytes != 9 {
				t.Fatalf("small = %+v", small)
			}
			args := map[string]any{"action": "read_resource", "server": h.name, "uri": "file:///notes/large.md"}
			if got, pages := model.pageAll(args, 0); got != largeResource || pages < 3 {
				t.Fatalf("paged resource: %d bytes in %d pages, want %d", len(got), pages, len(largeResource))
			}
			var logo seam.MCPContentPage
			result := model.read(map[string]any{"action": "read_resource", "server": h.name, "uri": "file:///notes/logo.png"}, &logo)
			if len(logo.Parts) != 1 || logo.Parts[0].Kind != "blob" || logo.Parts[0].SizeBytes != int64(len(imageBytes)) ||
				logo.Parts[0].Shown != "attached to this result" || !strings.Contains(logo.Text, "blob file:///notes/logo.png, image/png, 27 bytes") ||
				result.Canonical == nil || !hasBlock(result.Canonical.Content.Blocks, seam.ContentBlockResource) {
				t.Fatalf("binary resource = %+v", logo)
			}
			var memo seam.MCPContentPage
			model.read(map[string]any{"action": "read_resource", "server": h.name, "uri": "memo:///today"}, &memo)
			if memo.Text != "MARKMEMO memo:///today" {
				t.Fatalf("template read = %+v", memo)
			}
			if refusal := model.refused(map[string]any{"action": "read_resource", "server": h.name, "uri": "file:///missing"}); !strings.Contains(refusal, `the MCP server "asking" refused`) {
				t.Fatalf("missing resource: %q", refusal)
			}
			states, _ := h.manager.Status(context.Background())
			if s := states[0]; !s.OffersPrompts || s.PromptCount != 2 || !s.OffersResources || s.ResourceCount != 3 || s.ResourceTemplateCount != 1 {
				t.Fatalf("status = %+v", s)
			}
			h.contentReceipts()
			h.noTextInLogs()
		})
	}
}

// A server's list-changed notice refreshes its cached prompt and resource
// lists, as a tool list change refreshes the tool catalog.
func TestListChangedRefreshesPromptsAndResources(t *testing.T) {
	h := newHarness(t, contentServer(legacyProtocol, "", true), "")
	h.server.AddPrompt(&mcp.Prompt{Name: "later"}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		return &mcp.GetPromptResult{Messages: []*mcp.PromptMessage{}}, nil
	})
	h.server.AddResource(&mcp.Resource{URI: "file:///notes/later.txt", Name: "later"}, textResource("later"))
	deadline := time.Now().Add(10 * time.Second)
	for {
		states, _ := h.manager.Status(context.Background())
		if states[0].PromptCount == 3 && states[0].ResourceCount == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("lists not refreshed: %+v", states[0])
		}
		time.Sleep(10 * time.Millisecond)
	}
	var list seam.MCPPromptPage
	newModelSide(t, h).read(map[string]any{"action": "list_prompts", "server": h.name}, &list)
	if list.Count != 3 || list.Prompts[2].Name != "later" || list.Stale {
		t.Fatalf("prompt list after the notice = %+v", list)
	}
	if len(h.log.lines("server list refresh observed", "list=prompts")) == 0 || len(h.log.lines("server list refresh observed", "list=resources")) == 0 {
		t.Fatal("no refresh receipt")
	}
	h.contentReceipts()
}

func hasBlock(blocks []seam.ContentBlock, kind seam.ContentBlockType) bool {
	for _, block := range blocks {
		if block.Type == kind {
			return true
		}
	}
	return false
}
