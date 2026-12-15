// Package computeruse owns one observable, cancellable local desktop session.
package computeruse

import (
	"context"
	"time"
)

const Schema = "gormlin.computer-use.v1"
const InputMarker = 0x47524d4c

type Owner struct {
	OperationID    string        `json:"operation_id"`
	ConversationID string        `json:"conversation_id"`
	AgentID        string        `json:"agent_id"`
	TraceID        string        `json:"trace_id,omitempty"`
	ConfigRevision string        `json:"config_revision,omitempty"`
	HumanInputID   string        `json:"human_input_id,omitempty"`
	HumanInput     func() string `json:"-"`
}

// maxInspectNodes bounds one inspect. With no max_nodes an inspect returns the
// whole accessibility tree (project lead, 2026-11-10: a tree cut at 300 nodes hides
// the rest of the app from the agent, and from the person relying on it);
// this bound only stops a runaway tree and is reported as truncated.
const maxInspectNodes = 50000

type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Window struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ProcessID uint32 `json:"process_id"`
	App       string `json:"app,omitempty"`
	Bounds    Rect   `json:"bounds"`
	// State is the window's show state as the platform reports it: normal,
	// minimized, maximized (macOS adds fullscreen). Empty when not read.
	State string `json:"state,omitempty"`
}

type Element struct {
	ID           string   `json:"id"`
	ParentID     string   `json:"parent_id,omitempty"`
	Name         string   `json:"name,omitempty"`
	Description  string   `json:"description,omitempty"`
	Role         string   `json:"role"`
	AutomationID string   `json:"automation_id,omitempty"`
	ClassName    string   `json:"class_name,omitempty"`
	Value        string   `json:"value,omitempty"`
	RoleSource   string   `json:"role_source,omitempty"`
	Patterns     []string `json:"patterns,omitempty"`
	Bounds       Rect     `json:"bounds"`
	Enabled      bool     `json:"enabled"`
	Focused      bool     `json:"focused"`
	Offscreen    bool     `json:"offscreen"`
	Focusable    *bool    `json:"focusable,omitempty"`
	Password     bool     `json:"password"`
	ToggleState  string   `json:"toggle_state,omitempty"`
	Selected     *bool    `json:"selected,omitempty"`
	ExpandState  string   `json:"expand_state,omitempty"`
	ReadOnly     *bool    `json:"read_only,omitempty"`
	Required     *bool    `json:"required,omitempty"`
	Multiline    *bool    `json:"multiline,omitempty"`
	Level        *int     `json:"level,omitempty"`
}

// Request has no owner/session selector supplied by the model. ObservationID is
// validated by the parent; ExpectedBounds is stamped only by that authority.
type Request struct {
	// RecoveryID is stamped by the host, never trusted from a model request.
	RecoveryID     string `json:"recovery_id,omitempty"`
	Action         string `json:"action"`
	WindowID       string `json:"window_id,omitempty"`
	ElementID      string `json:"element_id,omitempty"`
	ObservationID  string `json:"observation_id,omitempty"`
	Text           string `json:"text,omitempty"`
	Key            string `json:"key,omitempty"`
	Button         string `json:"button,omitempty"`
	Executable     string `json:"executable,omitempty"`
	X              int    `json:"x,omitempty"`
	Y              int    `json:"y,omitempty"`
	ToX            int    `json:"to_x,omitempty"`
	ToY            int    `json:"to_y,omitempty"`
	DeltaX         int    `json:"delta_x,omitempty"`
	DeltaY         int    `json:"delta_y,omitempty"`
	MaxNodes       int    `json:"max_nodes,omitempty"`
	ExpectedBounds *Rect  `json:"expected_bounds,omitempty"`
	ReleaseAction  string `json:"release_action,omitempty"`
	// Width/Height are the requested outer size for window_resize.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
}

type Response struct {
	OK            bool    `json:"ok"`
	Cause         string  `json:"cause,omitempty"`
	Message       string  `json:"message,omitempty"`
	ObservationID string  `json:"observation_id,omitempty"`
	Window        *Window `json:"window,omitempty"`
	// Requested is what a window_* action asked for, beside Window (what the
	// platform reported afterward), so the model sees both. Nil for window_rect.
	Requested         *WindowRequest `json:"requested,omitempty"`
	ForegroundWindow  *Window        `json:"foreground_window,omitempty"`
	Windows           []Window       `json:"windows,omitempty"`
	Elements          []Element      `json:"elements,omitempty"`
	InspectAttempts   int            `json:"inspect_attempts,omitempty"`
	InspectWaitMS     int64          `json:"inspect_wait_ms,omitempty"`
	InspectReadyCause string         `json:"inspect_ready_cause,omitempty"`
	Text              string         `json:"text,omitempty"`
	Screenshot        []byte         `json:"screenshot_png,omitempty"`
	Truncated         bool           `json:"truncated,omitempty"`
	// EffectPossible is true when the action may have reached its target,
	// including failures/timeouts after admission. Never silently retry it.
	EffectPossible     bool `json:"effect_possible,omitempty"`
	CleanupUnconfirmed bool `json:"cleanup_unconfirmed,omitempty"`
}

type State struct {
	SchemaVersion string    `json:"schema_version"`
	Supported     bool      `json:"supported"`
	SessionID     string    `json:"session_id,omitempty"`
	Generation    uint64    `json:"generation"`
	Status        string    `json:"status"`
	Mode          string    `json:"mode"`
	Owner         Owner     `json:"owner"`
	Target        string    `json:"target,omitempty"`
	WindowID      string    `json:"window_id,omitempty"`
	Action        string    `json:"action,omitempty"`
	ElementID     string    `json:"element_id,omitempty"`
	ToolCallID    string    `json:"tool_call_id,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	ActionCount   uint64    `json:"action_count"`
	CanStop       bool      `json:"can_stop"`
	StartedAt     time.Time `json:"started_at,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Backend interface {
	Execute(context.Context, Request) (Response, error)
	Close() error
}

// Indicator owns an independent native message thread. Update returns after its
// visible text/mode has been applied; it cannot depend on a target UIA worker.
type Indicator interface {
	Show(State, func(reason string)) error
	Update(State) error
	Hide() error
}

// WindowRequest echoes a window_* request: the target state, and for
// window_move/window_resize the geometry that was asked for.
type WindowRequest struct {
	State  string `json:"state,omitempty"`
	X      *int   `json:"x,omitempty"`
	Y      *int   `json:"y,omitempty"`
	Width  *int   `json:"width,omitempty"`
	Height *int   `json:"height,omitempty"`
}
