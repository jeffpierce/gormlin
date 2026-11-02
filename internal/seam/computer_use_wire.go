package seam

// SchemaComputerUse is the one schema of the computer-use status query and
// Stop command, and of their reply.
const SchemaComputerUse = "gormlin.computer-use.v1"

// ComputerUseStatus is where the local desktop session is in its lifecycle.
type ComputerUseStatus string

const (
	ComputerUseIdle     ComputerUseStatus = "idle"
	ComputerUseActive   ComputerUseStatus = "active"
	ComputerUseStopping ComputerUseStatus = "stopping"
	ComputerUseStopped  ComputerUseStatus = "stopped"
	ComputerUseFailed   ComputerUseStatus = "failed"
)

// ComputerUseMode is how the session drives the desktop; empty when no session
// has chosen one.
type ComputerUseMode string

const (
	ComputerUseModeNone       ComputerUseMode = ""
	ComputerUseModeAutomation ComputerUseMode = "automation"
	ComputerUseModePointer    ComputerUseMode = "pointer"
)

// ComputerUseAction names the two requests the page may make.
type ComputerUseAction string

const (
	ComputerUseActionStatus ComputerUseAction = "status"
	ComputerUseActionStop   ComputerUseAction = "stop"
)

// ComputerUseRequest is a status query (no CommandID) or a Stop command
// (bounded CommandID).
type ComputerUseRequest struct {
	Action    ComputerUseAction `json:"action"`
	CommandID *string           `json:"command_id,omitempty"`
}

// ComputerUseOwner names the operation that holds the session.
type ComputerUseOwner struct {
	OperationID    string `json:"operation_id"`
	ConversationID string `json:"conversation_id"`
	AgentID        string `json:"agent_id"`
	TraceID        string `json:"trace_id,omitempty"`
	ConfigRevision string `json:"config_revision,omitempty"`
	HumanInputID   string `json:"human_input_id,omitempty"`
}

// ComputerUseState is one observation of the session.
type ComputerUseState struct {
	SchemaVersion string            `json:"schema_version"`
	Supported     bool              `json:"supported"`
	SessionID     string            `json:"session_id,omitempty"`
	Generation    uint64            `json:"generation"`
	Status        ComputerUseStatus `json:"status"`
	Mode          ComputerUseMode   `json:"mode"`
	Owner         ComputerUseOwner  `json:"owner"`
	Target        string            `json:"target,omitempty"`
	WindowID      string            `json:"window_id,omitempty"`
	Action        string            `json:"action,omitempty"`
	ElementID     string            `json:"element_id,omitempty"`
	ToolCallID    string            `json:"tool_call_id,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	ActionCount   uint64            `json:"action_count"`
	CanStop       bool              `json:"can_stop"`
	StartedAt     string            `json:"started_at,omitempty"`
	UpdatedAt     string            `json:"updated_at"`
}

// ComputerUseStatusReply answers both the status query and Stop.
type ComputerUseStatusReply struct {
	SchemaVersion string           `json:"schema_version"`
	State         ComputerUseState `json:"state"`
}
