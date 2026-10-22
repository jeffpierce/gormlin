package gemini

import (
	"encoding/json"
	"mime"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Gemini's JSON content Part is a union. Keeping the raw function-call args
// avoids decoding provider objects into an untrusted or lossy host structure.
func (d *decoder) part(p wirePart) (*seam.ContentBlock, *seam.ToolCall, string, error) {
	var state *seam.ProviderPartState
	if p.ThoughtSignature != "" {
		maxSignatureBytes := 256 << 10
		if rawPresent(p.InlineData) {
			maxSignatureBytes = maxMediaRecordBytes
		}
		if len(p.ThoughtSignature) > maxSignatureBytes || strings.ContainsAny(p.ThoughtSignature, "\r\n\x00") {
			return nil, nil, "", &protocolError{reason: "thought_signature_invalid"}
		}
		state = &seam.ProviderPartState{Format: seam.GeminiThoughtSignatureV1, Binding: d.binding, Signature: p.ThoughtSignature}
	}
	if rawPresent(p.InlineData) {
		// An image-output model answered with an image: keep and show it
		// (decode_media.go). Other media end the turn by name.
		block, err := d.inlineImage(p, state)
		return block, nil, "", err
	}
	if responsePartUnionInvalid(p) {
		return nil, nil, "", &protocolError{reason: "unsupported_response_part"}
	}
	if p.FunctionCall != nil {
		if !boundedToken(p.FunctionCall.Name, 128) || (p.FunctionCall.ID != "" && !boundedToken(p.FunctionCall.ID, 512)) || !jsonObject(p.FunctionCall.Args) {
			return nil, nil, "", &protocolError{reason: "invalid_tool_call_response"}
		}
		id, source := seam.ToolCallIdentity(p.FunctionCall.ID)
		providerID := p.FunctionCall.ID
		if providerID != "" && d.seenCalls[providerID] {
			return nil, nil, "", &protocolError{reason: "duplicate_provider_tool_id"}
		}
		if providerID != "" {
			d.seenCalls[providerID] = true
		}
		call := seam.ToolCall{ID: id, IDSource: source, Name: p.FunctionCall.Name, Arguments: append(json.RawMessage(nil), p.FunctionCall.Args...), Index: len(d.out.ToolCalls)}
		return &seam.ContentBlock{Type: seam.ContentBlockToolUse, ProviderPart: state, ToolCall: &call}, &call, providerID, nil
	}
	// Gemini streaming may emit an explicit empty text part as the final
	// signature/turn boundary. Preserve that canonical part even when the
	// current response carries no signature. An object with no recognized data
	// field remains an unsupported union member and fails closed.
	if p.Text == "" && !p.textPresent && !p.Thought && state == nil {
		return nil, nil, "", &protocolError{reason: "unsupported_response_part"}
	}
	typ := seam.ContentBlockText
	if p.Thought {
		typ = seam.ContentBlockReasoning
	}
	return &seam.ContentBlock{Type: typ, ProviderPart: state, Text: p.Text}, nil, "", nil
}

func (e *protocolError) attachPartFacts(part wirePart, index int) {
	e.hasPart = true
	e.partIndex = index
	e.hasInlineData = rawPresent(part.InlineData)
	e.inlineMIMEType = inlineMIMEType(part.InlineData)
	e.thought = part.Thought
	e.signatureBytes = len(part.ThoughtSignature)
}

func (e *protocolError) detail() string {
	if e == nil || !e.hasPart {
		return ""
	}
	return "reason=" + e.reason +
		" part_index=" + strconv.Itoa(e.partIndex) +
		" has_inline_data=" + strconv.FormatBool(e.hasInlineData) +
		" inline_mime_type=" + strconv.Quote(e.inlineMIMEType) +
		" thought=" + strconv.FormatBool(e.thought) +
		" signature_bytes=" + strconv.Itoa(e.signatureBytes)
}

func inlineMIMEType(raw json.RawMessage) string {
	if !rawPresent(raw) {
		return ""
	}
	var metadata struct {
		MIMEType string `json:"mimeType"`
	}
	if json.Unmarshal(raw, &metadata) != nil {
		return ""
	}
	if len(metadata.MIMEType) > 128 {
		return "[oversized]"
	}
	mediaType, _, err := mime.ParseMediaType(metadata.MIMEType)
	if err != nil || len(mediaType) > 128 {
		return "[invalid]"
	}
	return mediaType
}

func (d *decoder) emitTool(call seam.ToolCall, providerID string) error {
	content := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
	var item *string
	if providerID != "" {
		value := providerID
		item = &value
	}
	return d.emit(seam.StreamToolStarted, &content, item, nil)
}
