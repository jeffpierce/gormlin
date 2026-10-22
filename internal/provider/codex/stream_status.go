package codex

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Live status cards show what Codex is doing between assistant text: retries,
// model reroutes, plan updates and history imports. They ride the tool card
// lifecycle with legacy Data blocks only (never ToolCall/ToolResult blocks),
// so the message sink and crash recovery never retain them as transcript or
// replay them as tool history, and every event is marked Status so frame tool
// counts and harness recovery never mistake one for a tool that ran.
type statusCard struct {
	id   string
	open bool
}

// statusCardID is unique per card so frame accounting never sees a repeated
// start, even across redispatch rounds of one operation.
func statusCardID(prefix string) string {
	return prefix + "-" + string(seam.NewOpaqueID())
}

func statusBlock(fields map[string]any) *seam.Content {
	raw, _ := json.Marshal(fields)
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Data: raw}}}
}

func (a *Adapter) openStatusCard(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, card *statusCard,
	id, name string, args map[string]any) error {
	if card.open {
		return nil
	}
	rawArgs, _ := json.Marshal(args)
	itemID := id
	if err := a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolStarted,
		statusBlock(map[string]any{"tool_call_id": id, "name": name, "arguments": json.RawMessage(rawArgs)}), &itemID,
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(id), Name: name, Arguments: rawArgs, Status: true}); err != nil {
		return err
	}
	card.id, card.open = id, true
	return nil
}

func (a *Adapter) noteStatusCard(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, card *statusCard, note string) error {
	if !card.open {
		return nil
	}
	itemID := card.id
	delta := seam.TextContent(note)
	return a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolProgress, &delta, &itemID,
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(card.id), Note: note, Status: true})
}

func (a *Adapter) closeStatusCard(sink seam.StreamSink, seq *int64, messageID seam.OpaqueID, card *statusCard, text string) error {
	if !card.open {
		return nil
	}
	itemID := card.id
	card.open = false
	// The typed payload carries the result so frame-based tool accounting
	// sees this card as settled; the delta stays a legacy Data block.
	result := seam.ToolResult{ToolCallID: seam.OpaqueID(card.id), Content: seam.TextContent(text)}
	return a.emitWithToolEvent(sink, seq, messageID, seam.StreamToolCompleted,
		statusBlock(map[string]any{"tool_call_id": card.id, "content": text}), &itemID,
		&seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(card.id), Result: &result, Status: true})
}
