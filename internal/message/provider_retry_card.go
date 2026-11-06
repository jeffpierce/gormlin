package message

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type providerRetryCard struct {
	sink      *sequencedSink
	messageID seam.OpaqueID
	id        seam.OpaqueID
	name      string
	open      bool
}

func (c *providerRetryCard) start(failure provider.HTTPRetryFailure) error {
	c.id = seam.NewOpaqueID()
	c.name = failure.Provider + " retrying"
	args, _ := json.Marshal(map[string]any{"provider": failure.Provider, "status": failure.Status, "cause": failure.Cause})
	return c.emit(seam.StreamToolStarted, statusCardBlock(map[string]any{
		"tool_call_id": c.id, "name": c.name, "arguments": json.RawMessage(args),
	}), &seam.ToolStreamPayload{ToolCallID: c.id, Name: c.name, Arguments: args, Status: true})
}

func (c *providerRetryCard) progress(note string) error {
	delta := seam.TextContent(note)
	return c.emit(seam.StreamToolProgress, &delta, &seam.ToolStreamPayload{ToolCallID: c.id, Note: note, Status: true})
}

func (c *providerRetryCard) close(text string) error {
	content := seam.TextContent(text)
	result := seam.ToolResult{ToolCallID: c.id, Content: content}
	if err := c.emit(seam.StreamToolCompleted, statusCardBlock(map[string]any{
		"tool_call_id": c.id, "content": text,
	}), &seam.ToolStreamPayload{ToolCallID: c.id, Result: &result, Status: true}); err != nil {
		return err
	}
	c.open = false
	return nil
}

func (c *providerRetryCard) closeInsideAttempt(offset *offsetSink, localSequence int64, text string) error {
	content := seam.TextContent(text)
	result := seam.ToolResult{ToolCallID: c.id, Content: content}
	if err := offset.insertAt(localSequence, seam.StreamEvent{
		EventType: seam.StreamToolCompleted, MessageID: c.messageID,
		Delta:          statusCardBlock(map[string]any{"tool_call_id": c.id, "content": text}),
		ProviderItemID: stringPointer(string(c.id)),
		ToolEvent:      &seam.ToolStreamPayload{ToolCallID: c.id, Result: &result, Status: true},
	}); err != nil {
		return err
	}
	c.open = false
	return nil
}

func (c *providerRetryCard) emit(eventType seam.StreamEventType, delta *seam.Content, payload *seam.ToolStreamPayload) error {
	id := string(c.id)
	c.sink.seqMu.Lock()
	defer c.sink.seqMu.Unlock()
	sequence := nextSequence(c.sink)
	if err := c.sink.Emit(seam.StreamEvent{Sequence: sequence, EventType: eventType, MessageID: c.messageID,
		Delta: delta, ProviderItemID: &id, ToolEvent: payload}); err != nil {
		return err
	}
	c.sink.hostInserted++
	if eventType == seam.StreamToolStarted {
		c.open = true
	}
	return nil
}

func statusCardBlock(fields map[string]any) *seam.Content {
	raw, _ := json.Marshal(fields)
	return &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Data: raw}}}
}

func stringPointer(value string) *string { return &value }
