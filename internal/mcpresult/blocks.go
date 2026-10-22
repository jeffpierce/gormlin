package mcpresult

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

type remoteBlock struct {
	Type        string          `json:"type"`
	Text        string          `json:"text"`
	Data        string          `json:"data"`
	MIMEType    string          `json:"mimeType"`
	URI         string          `json:"uri"`
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Resource    json.RawMessage `json:"resource"`
}

func (m Mapper) block(ctx context.Context, raw json.RawMessage, index int, original seam.ToolResultArtifactRef, remaining *int) (seam.ContentBlock, error) {
	var source remoteBlock
	if err := json.Unmarshal(raw, &source); err != nil {
		return opaqueBlock("invalid", index, original), nil
	}
	metadata := blockMetadata(source, index, original, remaining)
	block := seam.ContentBlock{Data: metadata, Filename: displayField(source.Name), MediaType: displayField(source.MIMEType)}
	switch source.Type {
	case "text":
		if textFits(source.Text, *remaining) {
			block.Type, block.Text = seam.ContentBlockText, source.Text
			return block, nil
		}
		return m.attachment(ctx, block, []byte(source.Text), "text/plain", seam.ContentBlockDocument, "Text result stored as an attachment.")
	case "image", "audio", "document":
		data, err := base64.StdEncoding.DecodeString(source.Data)
		if err != nil {
			return opaqueBlock(source.Type, index, original), nil
		}
		if len(data) == 0 && source.Type == "image" {
			return opaqueBlock(source.Type, index, original), nil
		}
		kind := seam.ContentBlockDocument
		if source.Type == "audio" {
			kind = seam.ContentBlockAudio
		} else if source.Type == "image" && supportedImage(source.MIMEType) {
			kind = seam.ContentBlockImage
		}
		return m.attachment(ctx, block, data, source.MIMEType, kind, "")
	case "resource_link":
		if len(source.URI) > 4096 {
			return opaqueBlock(source.Type, index, original), nil
		}
		block.Type, block.URI = seam.ContentBlockResourceLink, source.URI
		block.Text = displayField(source.Title)
		if block.Text == "" {
			block.Text = displayField(source.Name)
		}
		return block, nil
	case "resource":
		return m.resource(ctx, source, block, index, original, remaining)
	default:
		return opaqueBlock(source.Type, index, original), nil
	}
}

func (m Mapper) attachment(ctx context.Context, block seam.ContentBlock, data []byte, mediaType string, kind seam.ContentBlockType, text string) (seam.ContentBlock, error) {
	mediaType, _, err := mime.ParseMediaType(mediaType)
	if err != nil || mediaType == "" {
		mediaType = "application/octet-stream"
	}
	if strings.HasPrefix(strings.ToLower(mediaType), "text/") && utf8.Valid(data) {
		frame, err := untrustedcontent.Text("mcp.result.attachment", string(data))
		if err != nil {
			return seam.ContentBlock{}, err
		}
		execution := tools.ExecutionContextFrom(ctx)
		untrustedcontent.Receipt(ctx, "mcp.result", string(execution.OperationID), "mcp.result.attachment", "frame", "remote MCP attachment text is untrusted", frame)
		data = []byte(frame.Text)
	}
	ref, err := m.put(ctx, data, mediaType)
	if err != nil {
		return seam.ContentBlock{}, err
	}
	block.Type, block.URI, block.MediaType, block.Size = kind, ref.URI, ref.MediaType, ref.Size
	block.Text = text
	return block, nil
}

func (m Mapper) resource(ctx context.Context, source remoteBlock, block seam.ContentBlock, index int, original seam.ToolResultArtifactRef, remaining *int) (seam.ContentBlock, error) {
	var resource struct {
		URI      string  `json:"uri"`
		MIMEType string  `json:"mimeType"`
		Text     *string `json:"text"`
		Blob     *string `json:"blob"`
	}
	if err := json.Unmarshal(source.Resource, &resource); err != nil {
		return opaqueBlock(source.Type, index, original), nil
	}
	source.URI = resource.URI
	block.Data = blockMetadata(source, index, original, remaining)
	block.MediaType = displayField(resource.MIMEType)
	if resource.Blob != nil {
		bytes, err := base64.StdEncoding.DecodeString(*resource.Blob)
		if err != nil {
			return opaqueBlock(source.Type, index, original), nil
		}
		return m.attachment(ctx, block, bytes, resource.MIMEType, seam.ContentBlockResource, "")
	}
	if resource.Text != nil {
		if textFits(*resource.Text, *remaining) {
			block.Type, block.Text = seam.ContentBlockResource, *resource.Text
			return block, nil
		}
		return m.attachment(ctx, block, []byte(*resource.Text), "text/plain", seam.ContentBlockResource, "Resource text stored as an attachment.")
	}
	return opaqueBlock(source.Type, index, original), nil
}

func opaqueBlock(_ string, index int, original seam.ToolResultArtifactRef) seam.ContentBlock {
	metadata, _ := json.Marshal(map[string]any{"block_index": index, "original_result": original})
	return seam.ContentBlock{Type: seam.ContentBlockOpaque, Text: fmt.Sprintf("Result block %d has an unsupported shape and is retained in the original result.", index+1),
		URI: original.URI, MediaType: original.MediaType, Size: original.Size, Data: metadata}
}

// Display metadata is bounded independently of the lossless original. Omitted
// fields stay retrievable by block index; no partial source value is invented.
func blockMetadata(source remoteBlock, index int, original seam.ToolResultArtifactRef, remaining *int) json.RawMessage {
	fields := map[string]any{"source_type": displayField(source.Type), "block_index": index, "original_result": original}
	for key, value := range map[string]string{
		"source_uri": source.URI, "title": source.Title, "description": source.Description,
		"name": source.Name, "mime_type": source.MIMEType,
	} {
		if len(value) <= 4096 && len(value) < *remaining/4 {
			fields[key] = value
		} else {
			fields["display_fields_retained_in"] = original
		}
	}
	metadata, _ := json.Marshal(fields)
	return metadata
}

func displayField(value string) string {
	if len(value) > 4096 {
		return ""
	}
	return value
}

func textFits(value string, remaining int) bool {
	// JSON escaping can expand source text, so count the actual wire projection.
	if len(value) > remaining {
		return false
	}
	encoded, _ := json.Marshal(value)
	return len(encoded)+1024 < remaining
}

func supportedImage(mediaType string) bool {
	switch strings.ToLower(mediaType) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}
