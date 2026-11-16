package mcpclient

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// renderPrompt writes a prompt's messages as text the agent reads, each under
// a line naming its number and role. Text is kept as the server wrote it; an
// embedded text resource is written under a line naming it; anything else is
// named where it stands, with its kind and size, and returned as a part.
func renderPrompt(result *mcp.GetPromptResult) (string, []seam.MCPContentPart) {
	var blocks []string
	var parts []seam.MCPContentPart
	if result.Description != "" {
		blocks = append(blocks, "[description]\n"+result.Description)
	}
	for i, message := range result.Messages {
		if message == nil {
			continue
		}
		body, part := renderContent(i+1, message.Content)
		if part != nil {
			parts = append(parts, *part)
		}
		blocks = append(blocks, fmt.Sprintf("[message %d, %s]\n%s", i+1, message.Role, body))
	}
	return strings.Join(blocks, "\n\n"), parts
}

func renderContent(index int, content mcp.Content) (string, *seam.MCPContentPart) {
	switch c := content.(type) {
	case *mcp.TextContent:
		return c.Text, nil
	case *mcp.ImageContent:
		return binaryPart(index, "image", c.MIMEType, "", c.Data)
	case *mcp.AudioContent:
		return binaryPart(index, "audio", c.MIMEType, "", c.Data)
	case *mcp.ResourceLink:
		return linkText(c), nil
	case *mcp.EmbeddedResource:
		if c.Resource == nil {
			return "(an embedded resource with no contents)", nil
		}
		if c.Resource.Blob != nil {
			return binaryPart(index, "resource", c.Resource.MIMEType, c.Resource.URI, c.Resource.Blob)
		}
		return fmt.Sprintf("(embedded resource %s%s)\n%s", c.Resource.URI, mimeSuffix(c.Resource.MIMEType), c.Resource.Text), nil
	case nil:
		return "(no content)", nil
	default:
		return fmt.Sprintf("(%s content left out: a prompt message cannot carry it)", contentKind(content)), nil
	}
}

func binaryPart(index int, kind, mime, uri string, data []byte) (string, *seam.MCPContentPart) {
	part := &seam.MCPContentPart{Index: index, Kind: kind, MIMEType: mime, SizeBytes: int64(len(data)), URI: uri, Data: data}
	where := ""
	if uri != "" {
		where = " " + uri
	}
	return fmt.Sprintf("(%s%s%s, %d bytes: listed in parts)", kind, where, mimeSuffix(mime), len(data)), part
}

func linkText(link *mcp.ResourceLink) string {
	var b strings.Builder
	fmt.Fprintf(&b, "(resource link %s", link.URI)
	if name := firstNonEmpty(link.Title, link.Name); name != "" {
		fmt.Fprintf(&b, " %q", name)
	}
	b.WriteString(mimeSuffix(link.MIMEType))
	if link.Size != nil {
		fmt.Fprintf(&b, ", %d bytes", *link.Size)
	}
	b.WriteString(")")
	return b.String()
}

func contentKind(content mcp.Content) string {
	switch content.(type) {
	case *mcp.ToolUseContent:
		return "tool_use"
	case *mcp.ToolResultContent:
		return "tool_result"
	}
	return fmt.Sprintf("%T", content)
}

// renderResource writes a resource's contents as text. One text contents is
// returned exactly as the server sent it; several are each written under a
// line naming their number, uri and type, and binary contents are named there
// with their size and returned as parts.
func renderResource(result *mcp.ReadResourceResult) (string, string, []seam.MCPContentPart) {
	if len(result.Contents) == 1 && result.Contents[0] != nil && result.Contents[0].Blob == nil {
		return result.Contents[0].Text, result.Contents[0].MIMEType, nil
	}
	var blocks []string
	var parts []seam.MCPContentPart
	for i, contents := range result.Contents {
		if contents == nil {
			continue
		}
		header := fmt.Sprintf("[contents %d: %s%s]\n", i+1, contents.URI, mimeSuffix(contents.MIMEType))
		if contents.Blob != nil {
			body, part := binaryPart(i+1, "blob", contents.MIMEType, contents.URI, contents.Blob)
			parts = append(parts, *part)
			blocks = append(blocks, header+body)
			continue
		}
		blocks = append(blocks, header+contents.Text)
	}
	return strings.Join(blocks, "\n\n"), "", parts
}

func mimeSuffix(mime string) string {
	if mime == "" {
		return ""
	}
	return ", " + mime
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
