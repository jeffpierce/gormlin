package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

const maxHostMCPReplyBytes = 4 << 20

func mcpHostToolResult(ctx context.Context, log *slog.Logger, callID, tool string, completion *hostCallCompletion) (*hostMCPToolResult, error) {
	if completion == nil {
		return nil, fmt.Errorf("codex: MCP host completion missing")
	}
	if completion.providerError != nil {
		return hostMCPResultFallback(completion.canonical, completion.requestKey,
			"The tool result could not be prepared as native media; the complete canonical result remains retained."), nil
	}
	result := &hostMCPToolResult{Content: []hostMCPContent{}, IsError: completion.canonical.IsError,
		StructuredContent: append(json.RawMessage(nil), completion.canonical.StructuredContent...),
		Meta:              hostMCPMetadata(completion.canonical, completion.requestKey)}
	budget := int64(0)
	if err := appendHostMCPContent(&result.Content, completion.provider.Content, 0, &budget, completion.canonical.OriginalResult); err != nil {
		return hostMCPResultFallback(completion.canonical, completion.requestKey, "The full result is retained but this reply exceeds the native MCP rendering limit."), nil
	}
	if supplement, compact := provider.MCPModelSupplement(completion.canonical.Metadata, completion.canonical.OriginalResult, true); compact {
		result.StructuredContent = nil // already in the framed text
		if supplement != "" {
			if err := appendHostMCPText(&result.Content, supplement, &budget); err != nil {
				return hostMCPResultFallback(completion.canonical, completion.requestKey, "The native reply projection exceeds its limit."), nil
			}
		}
	} else if completion.canonical.OriginalResult != nil {
		// MCP _meta is transport metadata; consumers need not show it to the
		// model. Keep the retrieval handle in model-visible content as well.
		kinds := make([]string, 0, len(completion.canonical.Content.Blocks))
		for _, block := range completion.canonical.Content.Blocks {
			kinds = append(kinds, string(block.Type))
		}
		observation := "Gormlin retained ordered result blocks: " + strings.Join(kinds, ", ") +
			". A consumer may omit unsupported media from the model's view. " +
			provider.ToolResultReadInstruction(*completion.canonical.OriginalResult)
		if err := appendHostMCPText(&result.Content, observation, &budget); err != nil {
			return hostMCPResultFallback(completion.canonical, completion.requestKey, "The native reply projection exceeds its limit."), nil
		}
	}
	if len(result.Content) == 0 {
		text := "Host tool returned no content."
		result.Content = append(result.Content, hostMCPText(text))
	}
	encoded, err := json.Marshal(result)
	if err == nil && fitMCPImages(ctx, log, callID, tool, result, len(encoded)) {
		if encoded, err = json.Marshal(result); err == nil && len(encoded) <= maxHostMCPReplyBytes {
			return result, nil
		}
	}
	return hostMCPResultFallback(completion.canonical, completion.requestKey, "The full result (images included) stays larger than Codex's 4 MB tool-reply limit even after Gormlin shrank its images, so it was withheld. The operator still sees the full result."), nil
}

func hostMCPMetadata(result seam.ToolResult, requestKey string) map[string]any {
	metadata := map[string]any{}
	if _, compact := provider.MCPModelSupplement(result.Metadata, result.OriginalResult, true); !compact && len(result.Metadata) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(result.Metadata))
		decoder.UseNumber()
		_ = decoder.Decode(&metadata)
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	key := "gormlin"
	if _, exists := metadata[key]; exists {
		key = "gormlin_host"
	}
	metadata[key] = map[string]string{"host_call_id": string(result.ToolCallID), "request_key": requestKey}
	return metadata
}

func hostMCPResultFallback(result seam.ToolResult, requestKey, reason string) *hostMCPToolResult {
	text := reason
	if _, compact := provider.MCPModelSupplement(result.Metadata, result.OriginalResult, true); compact {
		text += " " + untrustedcontent.Notice
	}
	if result.OriginalResult != nil {
		text += " " + provider.ToolResultReadInstruction(*result.OriginalResult)
	} else {
		text += " No original_result reference is available for retrieval."
	}
	return &hostMCPToolResult{Content: []hostMCPContent{hostMCPText(text)}, IsError: result.IsError,
		Meta: hostMCPMetadata(result, requestKey)}
}

func appendHostMCPContent(out *[]hostMCPContent, content seam.Content, depth int, budget *int64, original *seam.ToolResultArtifactRef) error {
	if depth > 16 {
		return fmt.Errorf("codex: MCP host result nesting exceeds limit")
	}
	for _, block := range content.Blocks {
		switch block.Type {
		case seam.ContentBlockText, seam.ContentBlockReasoning:
			text := block.Text
			if text == "" && len(block.Data) > 0 {
				text = string(block.Data)
			}
			if err := appendHostMCPText(out, text, budget); err != nil {
				return err
			}
		case seam.ContentBlockImage:
			input, err := codexImageInput(block)
			if err != nil || !strings.HasPrefix(input.URL, "data:"+block.MediaType+";base64,") {
				appendHostFallback(out, block, original, budget)
				continue
			}
			// Images are not charged to the text budget here: fitMCPImages
			// shrinks all of them together once the whole reply is known.
			media, data, _ := strings.Cut(strings.TrimPrefix(input.URL, "data:"), ";base64,")
			*out = append(*out, hostMCPContent{Type: "image", Data: &data, MimeType: &media})
		case seam.ContentBlockAudio:
			data, ok := attachmentData(block.Data)
			if !ok || block.Size <= 0 {
				appendHostFallback(out, block, original, budget)
				continue
			}
			media := block.MediaType
			*budget += int64(len(data)) + 96
			if *budget > maxHostMCPReplyBytes {
				return fmt.Errorf("codex: MCP host audio exceeds reply limit")
			}
			*out = append(*out, hostMCPContent{Type: "audio", Data: &data, MimeType: &media})
		case seam.ContentBlockDocument, seam.ContentBlockResource:
			if data, ok := attachmentData(block.Data); ok {
				uri, media := sourceURI(block), block.MediaType
				if uri == "" {
					appendHostFallback(out, block, original, budget)
					continue
				}
				*budget += int64(len(data)) + 128
				if *budget > maxHostMCPReplyBytes {
					return fmt.Errorf("codex: MCP host resource exceeds reply limit")
				}
				*out = append(*out, hostMCPContent{Type: "resource", Resource: &hostMCPEmbeddedResource{URI: uri, MimeType: media, Blob: &data}})
				continue
			}
			if block.Type == seam.ContentBlockResource && block.Text != "" {
				text, media := block.Text, block.MediaType
				uri := sourceURI(block)
				if uri == "" {
					appendHostFallback(out, block, original, budget)
					continue
				}
				*budget += int64(len(text)) + 128
				if *budget > maxHostMCPReplyBytes {
					return fmt.Errorf("codex: MCP host resource text exceeds reply limit")
				}
				*out = append(*out, hostMCPContent{Type: "resource", Resource: &hostMCPEmbeddedResource{URI: uri, MimeType: media, Text: &text}})
				continue
			}
			appendHostFallback(out, block, original, budget)
		case seam.ContentBlockResourceLink:
			uri, name, title, media := block.URI, block.Filename, block.Text, block.MediaType
			var description *string
			var source struct {
				Description string `json:"description"`
			}
			if json.Unmarshal(block.Data, &source) == nil && source.Description != "" {
				description = &source.Description
			}
			var size *int64
			if block.Size > 0 {
				size = &block.Size
			}
			*out = append(*out, hostMCPContent{Type: "resource_link", URI: &uri, Name: &name, Title: &title, Description: description, MimeType: &media, Size: size})
		case seam.ContentBlockOpaque:
			appendHostFallback(out, block, original, budget)
		case seam.ContentBlockToolResult:
			if block.ToolResult == nil {
				return fmt.Errorf("codex: MCP nested host result missing")
			}
			if err := appendHostMCPContent(out, block.ToolResult.Content, depth+1, budget, block.ToolResult.OriginalResult); err != nil {
				return err
			}
		case seam.ContentBlockToolUse:
			data, err := json.Marshal(block.ToolCall)
			if err != nil {
				return fmt.Errorf("codex: MCP nested host call is invalid")
			}
			if err := appendHostMCPText(out, string(data), budget); err != nil {
				return err
			}
		default:
			appendHostFallback(out, block, original, budget)
		}
	}
	return nil
}

func appendHostMCPText(out *[]hostMCPContent, text string, budget *int64) error {
	*budget += int64(len(text)) + 32
	if *budget > maxHostMCPReplyBytes {
		return fmt.Errorf("codex: MCP host text exceeds reply limit")
	}
	*out = append(*out, hostMCPText(text))
	return nil
}

func appendHostFallback(out *[]hostMCPContent, block seam.ContentBlock, original *seam.ToolResultArtifactRef, budget *int64) {
	text := provider.ToolBlockText(block, original)
	if err := appendHostMCPText(out, text, budget); err != nil {
		text = "This result block is retained in the original_result artifact."
		*out = append(*out, hostMCPText(text))
	}
}

func attachmentData(raw json.RawMessage) (string, bool) {
	var payload struct {
		Encoding string          `json:"encoding"`
		Data     string          `json:"data"`
		Source   json.RawMessage `json:"source"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.Data)
	return payload.Data, err == nil && len(decoded) > 0
}

func sourceURI(block seam.ContentBlock) string {
	var metadata struct {
		SourceURI string `json:"source_uri"`
	}
	var wrapped struct {
		Source json.RawMessage `json:"source"`
	}
	if json.Unmarshal(block.Data, &metadata) != nil {
		return ""
	}
	if metadata.SourceURI == "" && json.Unmarshal(block.Data, &wrapped) == nil && len(wrapped.Source) > 0 {
		_ = json.Unmarshal(wrapped.Source, &metadata)
	}
	if len(metadata.SourceURI) > 4096 {
		return ""
	}
	return metadata.SourceURI
}

func hostMCPText(text string) hostMCPContent {
	return hostMCPContent{Type: "text", Text: &text}
}
