package seam

const SchemaUIEvent = "gormlin.ui.event.v1"

// UIEventLevel is the severity the page gives an event.
type UIEventLevel string

const (
	UIEventDebug UIEventLevel = "debug"
	UIEventInfo  UIEventLevel = "info"
	UIEventWarn  UIEventLevel = "warn"
	UIEventError UIEventLevel = "error"
)

// UISurface names the page area an event came from; empty means unspecified.
type UISurface string

const (
	UISurfaceChat       UISurface = "chat"
	UISurfaceBoard      UISurface = "board"
	UISurfaceJobs       UISurface = "jobs"
	UISurfaceTeams      UISurface = "teams"
	UISurfaceBrowser    UISurface = "browser"
	UISurfaceAdmin      UISurface = "admin"
	UISurfaceShell      UISurface = "shell"
	UISurfaceOnboarding UISurface = "onboarding"
)

// UIEventValue is one value in UIEvent.Fields. The UI event route accepts only
// a string, a number, a boolean or null; the wire generator maps it to that
// union (tools/wiregen/overrides.go).
type UIEventValue any

// UIEvent is bounded, value-only operational context emitted by the page.
// Principal identity is host-stamped and never accepted from this payload.
// The fixed shell.focus.observe event is additionally validated by the host
// before it can request a read-only native focus classification.
type UIEvent struct {
	Level          UIEventLevel            `json:"level"`
	Event          string                  `json:"event"`
	Surface        UISurface               `json:"surface,omitempty"`
	OperationID    string                  `json:"operation_id,omitempty"`
	ConversationID string                  `json:"conversation_id,omitempty"`
	Cause          string                  `json:"cause,omitempty"`
	Fields         map[string]UIEventValue `json:"fields,omitempty"`
}

// UIEventAck acknowledges an accepted UI event and reports image-note queue state.
type UIEventAck struct {
	HostNoteQueued string `json:"host_note_queued,omitempty"`
}
