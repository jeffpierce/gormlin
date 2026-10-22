package seam

const SchemaUIEvent = "gormlin.ui.event.v1"

// UIEvent is bounded, value-only operational context emitted by the page.
// Principal identity is host-stamped and never accepted from this payload.
// The fixed shell.focus.observe event is additionally validated by the host
// before it can request a read-only native focus classification.
type UIEvent struct {
	Level          string         `json:"level"`
	Event          string         `json:"event"`
	Surface        string         `json:"surface,omitempty"`
	OperationID    string         `json:"operation_id,omitempty"`
	ConversationID string         `json:"conversation_id,omitempty"`
	Cause          string         `json:"cause,omitempty"`
	Fields         map[string]any `json:"fields,omitempty"`
}
