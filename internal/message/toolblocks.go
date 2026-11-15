package message

// toolblocks.go — the tool loop's stream emit helpers and the conversion
// from the registry's rich result shape (internal/tools Block) to the seam's
// canonical content blocks. Split from toolloop.go for
// the 300-line house limit; RunToolLoop (toolloop.go) is the only caller.

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// emitToolStarted emits gormlin.message.stream.v1's tool.started event for
// one call.
func emitToolStarted(sink *sequencedSink, messageID seam.OpaqueID, call tools.ToolCall) error {
	ev := seam.StreamEvent{
		Sequence:       nextSequence(sink),
		EventType:      seam.StreamToolStarted,
		MessageID:      messageID,
		ProviderItemID: providerToolItemID(call),
		ToolEvent:      &seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(call.ID), Name: call.Name, Arguments: call.Arguments},
		Delta:          &seam.Content{Blocks: []seam.ContentBlock{toolCallBlock(call)}},
	}
	return sink.Emit(ev)
}

// emitToolCompleted is the standalone completion helper. The loop uses the
// prepared result too, so its canonical continuation matches the retained event.
func emitToolCompleted(sink *sequencedSink, messageID seam.OpaqueID, call tools.ToolCall, result tools.ToolResult) error {
	_, ev, _ := prepareToolCompleted(sink, messageID, call, result)
	return sink.emitPrepared(ev)
}

// toolCompletedEvent builds gormlin.message.stream.v1's tool.completed event
// for one call's result. The delta block is the same enriched tool_result
// block the durable row carries (toolResultBlock). The page bridge consumes
// its canonical ToolResult; older retained rows remain readable at the edge.
func toolCompletedEvent(sequence int64, messageID seam.OpaqueID, call tools.ToolCall, result tools.ToolResult) seam.StreamEvent {
	ev := seam.StreamEvent{
		Sequence:       sequence,
		EventType:      seam.StreamToolCompleted,
		MessageID:      messageID,
		ProviderItemID: providerToolItemID(call),
		ToolEvent:      &seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(result.ToolCallID), Result: toolResultBlock(result).ToolResult},
		Delta:          &seam.Content{Blocks: []seam.ContentBlock{toolResultBlock(result)}},
	}
	if result.IsError {
		ev.UnderlyingCause = &seam.UnderlyingCause{
			Source: "internal/tools.Registry", Type: "tool_error", Message: result.Content,
		}
	}
	return ev
}

func providerToolItemID(call tools.ToolCall) *string {
	if call.ID == "" || call.IDSource == seam.ToolCallIDHost {
		return nil
	}
	id := call.ID
	return &id
}

// toolCallBlock and toolResultBlock are the parts RunToolLoop appends to the
// operation's accumulated assistant content for a single-row commit.
// The named ToolCall/ToolResult fields are the one canonical shape. Older
// retained rows may still have Text/Data mirrors; new rows do not duplicate
// arguments or results at the top level of the block.
func toolCallBlock(call tools.ToolCall) seam.ContentBlock {
	summary := tools.SummarizeToolCall(call.Name, call.Arguments)
	return seam.ContentBlock{
		Type: seam.ContentBlockToolUse,
		ToolCall: &seam.ToolCall{
			ID:        seam.OpaqueID(call.ID),
			IDSource:  call.IDSource,
			Name:      call.Name,
			Arguments: call.Arguments,
			Action:    summary.Action,
			Target:    summary.Target,
			Index:     call.Index,
		},
	}
}

func toolResultBlock(result tools.ToolResult) seam.ContentBlock {
	canonical := canonicalRegistryResult(result)
	return seam.ContentBlock{
		Type:       seam.ContentBlockToolResult,
		ToolResult: &canonical,
	}
}

func canonicalRegistryResult(result tools.ToolResult) seam.ToolResult {
	if result.Canonical != nil {
		canonical := *result.Canonical
		canonical.ToolCallID, canonical.IsError, canonical.EndTurn = seam.OpaqueID(result.ToolCallID), result.IsError, result.EndTurn
		return canonical
	}
	return seam.ToolResult{ToolCallID: seam.OpaqueID(result.ToolCallID),
		Content: seam.Content{Blocks: resultContentBlocks(result)}, IsError: result.IsError, EndTurn: result.EndTurn}
}

// resultContentBlocks converts the registry's rich result blocks
// (tools.Block: text/json/image) into canonical seam.ContentBlock parts for
// the tool_result's own Content:
//
//   - text  -> ContentBlockText carrying Text.
//   - json  -> ContentBlockText carrying the canonical JSON rendering in
//     Text and the raw JSON bytes in Data. seam deliberately has no
//     top-level json block type (messages.go:163-168): the structured
//     payload rides Data on an ordinary block.
//   - image -> ContentBlockImage carrying MediaType/URI/Filename/Size.
//     Image BYTES are never copied into the canonical block: seam Data is
//     json.RawMessage and raw image bytes would corrupt the row's JSON
//     marshaling; past the inline threshold the bytes live in the artifact
//     store and URI is the reference (seam/messages.go Data/URI contract).
//
// An empty Blocks slice falls back to one text block over Content, so a
// legacy handler's result still yields canonical content.
func resultContentBlocks(result tools.ToolResult) []seam.ContentBlock {
	if len(result.Blocks) == 0 {
		return []seam.ContentBlock{{Type: seam.ContentBlockText, Text: result.Content}}
	}
	out := make([]seam.ContentBlock, 0, len(result.Blocks))
	for _, b := range result.Blocks {
		switch b.Type {
		case tools.BlockTypeJSON:
			block := seam.ContentBlock{Type: seam.ContentBlockText, Text: b.Text}
			if len(b.Data) > 0 && json.Valid(b.Data) {
				block.Data = json.RawMessage(append([]byte(nil), b.Data...))
			}
			out = append(out, block)
		case tools.BlockTypeImage:
			out = append(out, seam.ContentBlock{
				Type:      seam.ContentBlockImage,
				MediaType: b.MediaType,
				URI:       b.URI,
				Filename:  b.Filename,
				Size:      b.Size,
				Generated: b.Generated,
			})
		default: // tools.BlockTypeText and any future kind's text rendering.
			out = append(out, seam.ContentBlock{Type: seam.ContentBlockText, Text: b.Text})
		}
	}
	return out
}
