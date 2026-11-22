package provider

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ImageCardName is the live row the user sees while a model generates an image.
const ImageCardName = "Generating image"

// The image card rides the provider status-card lifecycle: legacy Data blocks
// only (never ToolCall/ToolResult) and a ToolEvent marked Status, so the
// message sink and crash recovery never retain it as transcript or replay it
// as tool history, and frame tool counts never mistake it for a tool that ran.
// The durable record is the image block itself (or its named failure).

// ImageCardStart returns the tool.started delta and payload for one card.
func ImageCardStart(cardID, generator string) (*seam.Content, *seam.ToolStreamPayload) {
	args, _ := json.Marshal(map[string]any{"generator": generator})
	data, _ := json.Marshal(map[string]any{"tool_call_id": cardID, "name": ImageCardName, "arguments": json.RawMessage(args)})
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Data: data}}},
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(cardID), Name: ImageCardName, Arguments: args, Status: true}
}

// ImageCardDone returns the tool.completed delta, payload and, for a failure,
// the cause that makes the card a named error row.
func ImageCardDone(cardID string, block seam.ContentBlock) (*seam.Content, *seam.ToolStreamPayload, *seam.UnderlyingCause) {
	text := ImageCardText(block)
	data, _ := json.Marshal(map[string]any{"tool_call_id": cardID, "content": text})
	result := seam.ToolResult{ToolCallID: seam.OpaqueID(cardID), Content: seam.TextContent(text)}
	var cause *seam.UnderlyingCause
	if block.Generated != nil && block.Generated.Failure != nil {
		result.IsError = true
		cause = &seam.UnderlyingCause{Source: block.Generated.Tool, Type: "image_generation_failed",
			Reason: block.Generated.Failure.Code, Message: text}
	}
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Data: data}}},
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(cardID), Result: &result, Status: true}, cause
}

// ImageCardText is the one-line outcome shown on the card.
func ImageCardText(block seam.ContentBlock) string {
	g := block.Generated
	if g == nil {
		return "Image generation finished."
	}
	if g.Failure != nil {
		return "Image generation failed: " + g.Failure.Message
	}
	details := []string{}
	if g.Width > 0 && g.Height > 0 {
		details = append(details, fmt.Sprintf("%dx%d", g.Width, g.Height))
	}
	if g.Quality != "" {
		details = append(details, g.Quality+" quality")
	}
	if g.Generator != "" {
		details = append(details, seam.GeneratorDisplay(g.Generator))
	}
	if len(details) == 0 {
		return "Image generated and saved."
	}
	return "Image generated and saved (" + strings.Join(details, ", ") + ")."
}
