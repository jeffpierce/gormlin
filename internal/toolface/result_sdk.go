// Gormlin-native mapping onto the MCP SDK's content types. The rules it keeps
// came from the earlier implementation's result mapping: the seven block kinds,
// the document-to-embedded-resource rule with its deterministic gormlin:// URI,
// and the clamp note. Results carry no trust marking (the project lead's
// ruling: Gormlin's own tool results are platform content). Gormlin's
// tools.ToolResult has no StructuredContent field, so none is sent; and its
// Block has no Name/Title/Description members, so a resource link's name comes
// from Filename.
package toolface

import (
	"fmt"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// sdkCallResult maps a Gormlin tool result onto the SDK's call result,
// preserving block order, with the text clamp and spill (through clampText),
// deterministic gormlin:// URIs, and a private document marker.
//
// Rules the mapping follows:
//   - Image and audio blocks carry the raw bytes; the SDK base64-encodes them
//     when it marshals, so the bytes are never encoded twice here.
//   - A document has no MCP content variant: it is an embedded resource whose
//     resource _meta records gormlin.blockType=document.
//   - An empty result is an empty (non-nil) content list, never an error.
//   - IsError passes through; the owner's error code and the face name are
//     already part of the result text the caller supplies.
//
// Accepted encoding differences from the hand-written wire: the SDK encoder
// escapes HTML characters inside strings (decoded text is identical), and an
// embedded text resource with empty text loses its "text" member.
//
// The error result is reserved for mapping failures; no block kind produces one.
func (s *Server) sdkCallResult(toolName string, result tools.ToolResult) (*mcp.CallToolResult, error) {
	blocks := result.Blocks
	if len(blocks) == 0 && result.Content != "" {
		// A handler that returned only the text rendering still reaches the caller.
		blocks = []tools.Block{{Type: tools.BlockTypeText, Text: result.Content}}
	}
	content := make([]mcp.Content, 0, len(blocks))
	for index, block := range blocks {
		content = append(content, s.sdkContentBlock(toolName, index, block))
	}
	return &mcp.CallToolResult{Content: content, IsError: result.IsError}, nil
}

func (s *Server) sdkContentBlock(toolName string, index int, block tools.Block) mcp.Content {
	switch block.Type {
	case tools.BlockTypeText:
		return &mcp.TextContent{Text: s.clampText(toolName, block.Text)}
	case tools.BlockTypeJSON:
		if block.Text != "" {
			return &mcp.TextContent{Text: s.clampText(toolName, block.Text)}
		}
		return &mcp.TextContent{Text: s.clampText(toolName, string(block.Data))}
	case tools.BlockTypeImage:
		mediaType := block.MediaType
		if mediaType == "" {
			mediaType = "image/png"
		}
		return &mcp.ImageContent{Data: block.Data, MIMEType: mediaType}
	case "audio":
		return &mcp.AudioContent{Data: block.Data, MIMEType: block.MediaType}
	case "document":
		return sdkEmbeddedResource(toolName, index, "document", block)
	case "embedded_resource":
		return sdkEmbeddedResource(toolName, index, "embedded-resource", block)
	case "resource", "resource_link":
		name := block.Filename
		if name == "" {
			name = "tool result resource"
		}
		uri := block.URI
		if uri == "" {
			uri = resultResourceURI(toolName, index, "resource-link")
		}
		return &mcp.ResourceLink{URI: uri, Name: name, MIMEType: block.MediaType, Size: optionalInt64(block.Size)}
	default:
		return &mcp.TextContent{Text: fmt.Sprintf("[unrecognized tool-result block type %q]", block.Type)}
	}
}

func sdkEmbeddedResource(toolName string, index int, kind string, block tools.Block) mcp.Content {
	uri := block.URI
	if uri == "" {
		uri = resultResourceURI(toolName, index, kind)
	}
	resource := &mcp.ResourceContents{URI: uri, MIMEType: block.MediaType}
	if block.Type == "document" {
		// MCP has no document union member; this private metadata records the
		// source kind so a paired reader maps the resource back to a document.
		resource.Meta = mcp.Meta{"gormlin.blockType": "document"}
	}
	if len(block.Data) > 0 {
		resource.Blob = block.Data
	} else {
		resource.Text = block.Text
	}
	return &mcp.EmbeddedResource{Resource: resource}
}

// resultResourceURI names a block that has no URI of its own, deterministically
// by tool, kind and position, so no local path ever reaches the caller.
func resultResourceURI(toolName string, index int, kind string) string {
	return fmt.Sprintf("gormlin://tool-result/%s/%s/%d", kind, url.PathEscape(toolName), index)
}

func optionalInt64(value int64) *int64 {
	if value == 0 {
		return nil
	}
	return &value
}
