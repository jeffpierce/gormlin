// ported from gormlin-app internal/mcp/server/result.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the mapped value is W's tools.ToolResult (Content string +
// ordered Blocks + IsError) rather than the quarry's interface{} union of
// string / tools.ToolResult / tools.ImageResult / raw value, because W's
// registry always returns a ToolResult; the quarry's per-shape switch
// therefore collapses into the Blocks walk plus one Content fallback. The
// seven block kinds, the document-to-embedded-resource rule with its
// deterministic gormlin:// URI, the no-HTML-escaping rule and the clamp note
// are all preserved. The wire types came from the quarry's parent internal/mcp
// package, which W does not have, so they are declared here.
// divergences: the contract's "Every result this face returns is marked
// untrusted data" is applied as an `_meta` member on every tools/call result
// (untrusted()); the quarry had no such marking. W's tools.ToolResult has no
// StructuredContent field, so the quarry's separate structuredContent envelope
// member is not carried — named here rather than silently absent, and it
// returns the moment W's ToolResult grows one. W's Block has no Name/Title/
// Description members, so a resource link's name comes from Filename.
package toolface

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// ContentBlock is MCP's content union as it goes out on this face.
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

// untrustedMeta marks every result this face returns as untrusted data
// (palace-tool-face.v1.md). A memory body does not become an instruction
// channel by arriving through this face, and the marking travels with the
// result rather than being mixed into its text, so no content byte is mangled
// to carry it.
const untrustedMeta = `{"gormlin.untrusted_data":true}`

func (s *Server) untrusted(result ToolsCallResult) ToolsCallResult {
	result.Meta = json.RawMessage(untrustedMeta)
	return result
}

func textBlock(text string) ContentBlock {
	return ContentBlock{Type: "text", Text: &text}
}

// toolResultCallResult maps W's internal result envelope onto MCP's exact wire
// union, preserving order. MCP calls an embedded resource `type:"resource"`; a
// local document has no MCP content variant, so it becomes an embedded
// resource with a deterministic gormlin:// URI rather than a nonstandard
// document block or a local-path leak.
func (s *Server) toolResultCallResult(toolName string, result tools.ToolResult) ToolsCallResult {
	blocks := result.Blocks
	if len(blocks) == 0 {
		if result.Content == "" {
			return ToolsCallResult{Content: []ContentBlock{}, IsError: result.IsError}
		}
		// The registry normally fills Blocks itself; a handler that returned
		// only the text rendering still reaches the caller.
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
		// W's json block is a text rendering of a marshalled value; it goes out
		// as a text block, already unescaped by tools.MarshalResult.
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
		// The contract admits seven kinds. Keep a forward-compatible value
		// visible rather than emitting malformed MCP JSON.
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
		// MCP has no document union member. This private metadata records the
		// source semantic kind so a paired reader maps the standard embedded
		// resource back to document without relying on MIME guesses.
		resource.Meta = json.RawMessage(`{"gormlin.blockType":"document"}`)
	}
	if len(block.Data) > 0 {
		encoded := base64.StdEncoding.EncodeToString(block.Data)
		resource.Blob = &encoded
	} else {
		// A text resource requires its text member even when empty, so this
		// deliberately does not use optionalString.
		text := block.Text
		resource.Text = &text
	}
	return ContentBlock{Type: "resource", Resource: resource}
}

func resultResourceURI(toolName string, index int, kind string) string {
	return fmt.Sprintf("gormlin://tool-result/%s/%s/%d", kind, url.PathEscape(toolName), index)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func optionalInt64(value int64) *int64 {
	if value == 0 {
		return nil
	}
	return &value
}
