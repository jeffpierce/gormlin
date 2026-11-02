package seam

import "encoding/json"

// PageStreamEvent is gormlin.message.stream.v1 as posted to the page: every
// StreamEvent field marshals as-is, but delta is the flat per-event-type
// PageStreamDelta instead of canonical blocks. It is presentation for the page
// wire only; the seam StreamEvent and everything durable keep canonical blocks.
// Keep the non-delta fields identical to StreamEvent.
type PageStreamEvent struct {
	Envelope
	StreamID        OpaqueID           `json:"stream_id"`
	Sequence        int64              `json:"sequence"`
	EventType       StreamEventType    `json:"event_type"`
	MessageID       OpaqueID           `json:"message_id"`
	Delta           *PageStreamDelta   `json:"delta"`
	ProviderItemID  *string            `json:"provider_item_id"`
	ProviderPhase   *string            `json:"provider_phase,omitempty"`
	Terminal        bool               `json:"terminal"`
	UnderlyingCause *UnderlyingCause   `json:"underlying_cause"`
	ToolEvent       *ToolStreamPayload `json:"tool_event,omitempty"`
}

// NewPageStreamEvent pairs a canonical stream event with its flat page delta.
func NewPageStreamEvent(ev StreamEvent, delta *PageStreamDelta) PageStreamEvent {
	return PageStreamEvent{Envelope: ev.Envelope, StreamID: ev.StreamID, Sequence: ev.Sequence,
		EventType: ev.EventType, MessageID: ev.MessageID, Delta: delta, ProviderItemID: ev.ProviderItemID,
		ProviderPhase: ev.ProviderPhase, Terminal: ev.Terminal, UnderlyingCause: ev.UnderlyingCause, ToolEvent: ev.ToolEvent}
}

// PageStreamDelta is the flat page payload of one stream event. Which fields
// are present follows the event type: message.* lifecycle events carry no delta
// (null); content.delta and reasoning.delta carry Text (and Images);
// tool.started carries ToolCallID, Name, Arguments, Action, Target;
// tool.progress carries ToolCallID, Note; tool.completed carries ToolCallID and
// exactly one of Result or Error. Status marks a provider status card.
type PageStreamDelta struct {
	Text       *string          `json:"text,omitempty"`
	Images     []PageDeltaImage `json:"images,omitempty"`
	ToolCallID *string          `json:"tool_call_id,omitempty"`
	Name       *string          `json:"name,omitempty"`
	// Arguments is the model-supplied tool argument JSON (null when none).
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Action    *string         `json:"action,omitempty"`
	Target    *string         `json:"target,omitempty"`
	Note      *string         `json:"note,omitempty"`
	// Result is the tool outcome: canonical Content, or a retained legacy string
	// or JSON value from adapters that predate canonical tool results.
	Result            json.RawMessage        `json:"result,omitempty"`
	Error             *PageToolError         `json:"error,omitempty"`
	DurationMS        *int64                 `json:"duration_ms,omitempty"`
	IsError           *bool                  `json:"is_error,omitempty"`
	ResultMetadata    json.RawMessage        `json:"result_metadata,omitempty"`
	StructuredContent json.RawMessage        `json:"structured_content,omitempty"`
	OriginalResult    *ToolResultArtifactRef `json:"original_result,omitempty"`
	Status            bool                   `json:"status,omitempty"`
}

// PageToolError is a failed tool.completed outcome. Content preserves the
// tool's ordered content (media, partial observations) on canonical results.
type PageToolError struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Content *Content `json:"content,omitempty"`
}

// PageDeltaImage is a model-produced image (or its named failure) carried
// beside a content delta's text: the stored object reference, type, size and
// provenance. Never bytes.
type PageDeltaImage struct {
	Type           string          `json:"type"`
	URI            string          `json:"uri"`
	MediaType      string          `json:"media_type"`
	Size           int64           `json:"size"`
	Filename       string          `json:"filename"`
	ProviderItemID string          `json:"provider_item_id"`
	Generated      *GeneratedMedia `json:"generated"`
}
