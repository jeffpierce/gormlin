// ported from the earlier implementation's MCP server result mapping.
// ported 2026-09-21
// seam adaptation: the mapped value is Gormlin's tools.ToolResult (Content string +
// ordered Blocks + IsError) rather than the earlier implementation's interface{} union of
// string / tools.ToolResult / tools.ImageResult / raw value, because Gormlin's
// registry always returns a ToolResult; its per-shape switch
// therefore collapses into the Blocks walk plus one Content fallback.
// divergences: the face now answers through the MCP SDK (result_sdk.go), so
// these hand-written wire types serve only the tests: they are the parity
// oracle the SDK mapping is checked against, and the shape the tests decode a
// raw tools/call result into.
package toolface

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// ContentBlock is MCP's content union as the tests read it off the wire.
type ContentBlock struct {
	Type        string            `json:"type"`
	Text        *string           `json:"text,omitempty"`
	Data        *string           `json:"data,omitempty"`
	MimeType    *string           `json:"mimeType,omitempty"`
	URI         *string           `json:"uri,omitempty"`
	Name        *string           `json:"name,omitempty"`
	Title       *string           `json:"title,omitempty"`
	Description *string           `json:"description,omitempty"`
	Size        *int64            `json:"size,omitempty"`
	Resource    *ResourceContents `json:"resource,omitempty"`
}

// ResourceContents is the nested MCP resource union an embedded resource
// carries. Exactly one of Text and Blob is set; Blob is base64 on the wire.
type ResourceContents struct {
	URI      string          `json:"uri"`
	MimeType *string         `json:"mimeType,omitempty"`
	Text     *string         `json:"text,omitempty"`
	Blob     *string         `json:"blob,omitempty"`
	Meta     json.RawMessage `json:"_meta,omitempty"`
}

// ToolsCallResult is the tools/call wire result.
type ToolsCallResult struct {
	Content []ContentBlock  `json:"content"`
	IsError bool            `json:"isError,omitempty"`
	Meta    json.RawMessage `json:"_meta,omitempty"`
}

func textBlock(text string) ContentBlock {
	return ContentBlock{Type: "text", Text: &text}
}

// toolResultCallResult is the hand-written mapping of Gormlin's result
// envelope onto MCP's wire union, preserving order: the oracle the SDK
// mapping's parity test compares against.
func (s *Server) toolResultCallResult(toolName string, result tools.ToolResult) ToolsCallResult {
	blocks := result.Blocks
	if len(blocks) == 0 {
		if result.Content == "" {
			return ToolsCallResult{Content: []ContentBlock{}, IsError: result.IsError}
		}
		blocks = []tools.Block{{Type: tools.BlockTypeText, Text: result.Content}}
	}
	content := make([]ContentBlock, 0, len(blocks))
	for index, block := range blocks {
		content = append(content, s.contentBlockToMCP(toolName, index, block))
	}
	return ToolsCallResult{Content: content, IsError: result.IsError}
}

func (s *Server) contentBlockToMCP(toolName string, index int, block tools.Block) ContentBlock {
	switch block.Type {
	case tools.BlockTypeText:
		return textBlock(s.clampText(toolName, block.Text))
	case tools.BlockTypeJSON:
		if block.Text != "" {
			return textBlock(s.clampText(toolName, block.Text))
		}
		return textBlock(s.clampText(toolName, string(block.Data)))
	case tools.BlockTypeImage:
		encoded := base64.StdEncoding.EncodeToString(block.Data)
		mediaType := block.MediaType
		if mediaType == "" {
			mediaType = "image/png"
		}
		return ContentBlock{Type: "image", Data: &encoded, MimeType: &mediaType}
	case "audio":
		encoded := base64.StdEncoding.EncodeToString(block.Data)
		mediaType := block.MediaType
		return ContentBlock{Type: "audio", Data: &encoded, MimeType: &mediaType}
	case "document":
		return embeddedResourceBlock(toolName, index, "document", block)
	case "embedded_resource":
		return embeddedResourceBlock(toolName, index, "embedded-resource", block)
	case "resource", "resource_link":
		name := block.Filename
		if name == "" {
			name = "tool result resource"
		}
		uri := block.URI
		if uri == "" {
			uri = resultResourceURI(toolName, index, "resource-link")
		}
		return ContentBlock{
			Type:     "resource_link",
			URI:      &uri,
			Name:     &name,
			MimeType: optionalString(block.MediaType),
			Size:     optionalInt64(block.Size),
		}
	default:
		return textBlock(fmt.Sprintf("[unrecognized tool-result block type %q]", block.Type))
	}
}

func embeddedResourceBlock(toolName string, index int, kind string, block tools.Block) ContentBlock {
	uri := block.URI
	if uri == "" {
		uri = resultResourceURI(toolName, index, kind)
	}
	resource := &ResourceContents{URI: uri, MimeType: optionalString(block.MediaType)}
	if block.Type == "document" {
		resource.Meta = json.RawMessage(`{"gormlin.blockType":"document"}`)
	}
	if len(block.Data) > 0 {
		encoded := base64.StdEncoding.EncodeToString(block.Data)
		resource.Blob = &encoded
	} else {
		// The hand-written wire kept a text resource's text member even when
		// empty; the SDK omits it (result_sdk.go names that difference).
		text := block.Text
		resource.Text = &text
	}
	return ContentBlock{Type: "resource", Resource: resource}
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
