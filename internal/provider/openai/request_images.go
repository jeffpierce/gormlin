package openai

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI accepts png/jpeg/gif/webp as data URLs. Per-image bound follows the
// documented 20MB image limit; the whole body stays under the 32MB request bound.
const maxOpenAIImageBytes = 20_000_000

// wirePart is the adapter-internal ordered user content. Image parts carry a
// ready data URL; it is converted to the endpoint's wire shape at the edge.
type wirePart struct {
	Type     string `json:"type"` // "text", "image", "file" or "audio"
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	// FileData is a file part's data URL and an audio part's bare base64;
	// Filename is the file's name and an audio part's format token (wav, mp3).
	FileData string `json:"file_data,omitempty"`
	Filename string `json:"filename,omitempty"`
	// generated marks an earlier model-generated image sent back as user-side
	// input (request_generated_images.go): not a user attachment, so the
	// "chat completions user images sent" receipt leaves it out.
	generated bool
}

// SupportsImageInputFor accepts the selected model when its retained
// capabilities list "image" as an input modality. When the inventory reports
// no modality information (nil capabilities or an empty list) OpenAI's own
// 400 is the authority, so image input is allowed rather than refused locally.
func (a *Adapter) SupportsImageInputFor(req seam.DispatchRequest) bool {
	if req.RouteModel == nil || req.RouteModel.Capabilities == nil || len(req.RouteModel.Capabilities.InputModalities) == 0 {
		return true
	}
	for _, m := range req.RouteModel.Capabilities.InputModalities {
		if m == "image" {
			return true
		}
	}
	return false
}

// SupportsImageInput is the model-agnostic form of SupportsImageInputFor.
func (*Adapter) SupportsImageInput() bool { return true }

func imageDataURL(block seam.ContentBlock) (string, error) {
	switch block.MediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", refuseDetail("image_type_unsupported", "media type "+strconv.Quote(block.MediaType))
	}
	if len(block.Data) == 0 || string(block.Data) == "null" {
		return "", refuseDetail("image_data_invalid", "image has no hydrated data")
	}
	var payload struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}
	if err := json.Unmarshal(block.Data, &payload); err != nil || payload.Encoding != "base64" || payload.Data == "" {
		return "", refuseDetail("image_data_invalid", "hydrated image is not non-empty base64")
	}
	if len(payload.Data) > maxOpenAIImageBytes*4/3+8 {
		return "", refuseDetail("image_too_large", fmt.Sprintf("encoded image exceeds the %d byte limit", maxOpenAIImageBytes))
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return "", refuseDetail("image_data_invalid", "hydrated image base64 does not decode")
	}
	if len(decoded) > maxOpenAIImageBytes {
		return "", refuseDetail("image_too_large", fmt.Sprintf("image is %d bytes, over the %d byte limit", len(decoded), maxOpenAIImageBytes))
	}
	if block.Size > 0 && int64(len(decoded)) != block.Size {
		return "", refuseDetail("image_data_invalid", fmt.Sprintf("decoded size %d does not match declared size %d", len(decoded), block.Size))
	}
	return "data:" + block.MediaType + ";base64," + payload.Data, nil
}

// toolResultParts renders a tool result that carries at least one hydrated
// image as ordered text and image parts, for a Responses function_call_output.
// It returns nil when the result has no hydrated image; the caller then sends
// the text form. An image the authority did not hydrate (trimmed, or over the
// request budget) keeps its text reference.
func toolResultParts(result seam.ToolResult) ([]wirePart, error) {
	parts := make([]wirePart, 0, len(result.Content.Blocks)+1)
	images := 0
	for _, block := range result.Content.Blocks {
		if block.Type == seam.ContentBlockImage && len(block.Data) > 0 && string(block.Data) != "null" {
			url, err := imageDataURL(block)
			if err != nil {
				return nil, err
			}
			parts = append(parts, wirePart{Type: "image", ImageURL: url})
			images++
			continue
		}
		if text := provider.ToolBlockText(block, result.OriginalResult); text != "" {
			parts = append(parts, wirePart{Type: "text", Text: text})
		}
	}
	if images == 0 {
		return nil, nil
	}
	if supplement := provider.ToolResultSupplement(result.StructuredContent, result.Metadata, result.OriginalResult); supplement != "" {
		parts = append(parts, wirePart{Type: "text", Text: supplement})
	}
	return parts, nil
}

func hasImagePart(parts []wirePart) bool {
	for _, p := range parts {
		if p.Type == "image" {
			return true
		}
	}
	return false
}

// hasAttachmentPart reports a message the endpoint renders as ordered content
// parts: an attachment-only message must survive, not collapse to no message.
func hasAttachmentPart(parts []wirePart) bool {
	for _, p := range parts {
		switch p.Type {
		case "image", "file", "audio":
			return true
		}
	}
	return false
}

// responsesContent renders ordered parts as Responses input content.
func responsesContent(parts []wirePart) []map[string]any {
	out := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		if p.Type == "file" {
			out = append(out, map[string]any{"type": "input_file", "file_data": p.FileData, "filename": p.Filename})
		} else if p.Type == "audio" {
			out = append(out, map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": p.FileData, "format": p.Filename}})
		} else if p.Type == "image" {
			out = append(out, map[string]any{"type": "input_image", "image_url": p.ImageURL})
		} else if p.Text != "" {
			out = append(out, map[string]any{"type": "input_text", "text": p.Text})
		}
	}
	return out
}

// openAIAttachmentRoute reports a route that takes an attached file as a
// native OpenAI content part: the API route (input_file on Responses, a file
// part on Chat Completions) and the subscription Responses route. A compat
// host speaks the Chat Completions shape without taking one, so it is not one.
func openAIAttachmentRoute(routeTypeID string) bool {
	return routeTypeID == RouteType || routeTypeID == SubscriptionRouteType
}

// sendsAttachment reports a user turn whose route takes the file natively.
func (b *requestBuilder) sendsAttachment(role string) bool {
	return role == "user" && !b.compat && openAIAttachmentRoute(b.binding.RouteTypeID)
}

// attachmentPart renders one attached file as the ordered part its endpoint
// takes: a document as a file part, audio as input_audio.
func attachmentPart(block seam.ContentBlock) (wirePart, error) {
	if block.Type == seam.ContentBlockAudio {
		return audioInputPart(block)
	}
	return subscriptionFilePart(block)
}

// maxOpenAIAudioBytes matches the per-file bound the attachment path already
// applies; the whole request body stays under the same 32 MiB bound.
const maxOpenAIAudioBytes = 20_000_000

// audioFormat names the format token OpenAI's input_audio takes, or false for
// an audio type it does not take, so no invalid format is ever sent.
func audioFormat(mediaType string) (string, bool) {
	switch mediaType {
	case "audio/wav", "audio/wave", "audio/x-wav":
		return "wav", true
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
		return "mp3", true
	}
	return "", false
}

// audioInputPart carries a hydrated audio block as input_audio: its bare base64
// data and its format token.
func audioInputPart(block seam.ContentBlock) (wirePart, error) {
	format, ok := audioFormat(block.MediaType)
	if !ok {
		return wirePart{}, refuseDetail("file_type_unsupported", "audio media type "+strconv.Quote(block.MediaType)+" has no input_audio format")
	}
	var payload struct{ Encoding, Data string }
	if len(block.Data) == 0 || json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return wirePart{}, refuseDetail("file_data_invalid", "audio has no hydrated base64 data")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return wirePart{}, refuseDetail("file_data_invalid", "hydrated audio base64 does not decode")
	}
	if len(decoded) > maxOpenAIAudioBytes {
		return wirePart{}, refuseDetail("file_too_large", fmt.Sprintf("audio is %d bytes, over the %d byte limit", len(decoded), maxOpenAIAudioBytes))
	}
	if block.Size > 0 && int64(len(decoded)) != block.Size {
		return wirePart{}, refuseDetail("file_data_invalid", fmt.Sprintf("decoded size %d does not match declared size %d", len(decoded), block.Size))
	}
	return wirePart{Type: "audio", FileData: payload.Data, Filename: format}, nil
}

// chatMessages rewrites messages carrying an attachment with Chat Completions
// content parts; other messages are emitted unchanged. A file part is Chat's
// nested file object, and an audio part is input_audio with its data and
// format (no other part types are invented for a compat host).
func chatMessages(messages []wireMessage) []any {
	out := make([]any, 0, len(messages))
	for _, m := range messages {
		if !hasAttachmentPart(m.Parts) {
			m.Parts = nil
			out = append(out, m)
			continue
		}
		content := make([]map[string]any, 0, len(m.Parts))
		for _, p := range m.Parts {
			switch p.Type {
			case "image":
				content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": p.ImageURL}})
			case "file":
				content = append(content, map[string]any{"type": "file", "file": map[string]any{"filename": p.Filename, "file_data": p.FileData}})
			case "audio":
				content = append(content, map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": p.FileData, "format": p.Filename}})
			default:
				if p.Text != "" {
					content = append(content, map[string]any{"type": "text", "text": p.Text})
				}
			}
		}
		out = append(out, map[string]any{"role": m.Role, "content": content})
	}
	return out
}
