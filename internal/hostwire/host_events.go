package hostwire

// Package hostwire holds the wire types of the host-originated events and
// replies the bridge layer itself owns, kept free of the bridge package's heavy
// dependencies so tools/wiregen can type-check it:
// gormlin.host.ready.v1, gormlin.config.file.status.v1, the shell context menu
// events, window control and the bridge error payload. They are the single definition the page types are generated
// from (tools/wiregen); the host composes the values and encodes them through
// OutboundWire.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// HostReadyBinding is one gormlin.host.ready.v1 binding row.
type HostReadyBinding struct {
	ModelBindingID   string             `json:"model_binding_id"`
	AccountID        string             `json:"account_id"`
	AccountLabel     string             `json:"account_label"`
	RouteInstanceID  string             `json:"route_instance_id"`
	RouteTypeID      string             `json:"route_type_id"`
	BillingLaneID    string             `json:"billing_lane_id"`
	BillingLaneLabel string             `json:"billing_lane_label"`
	RouteLabel       string             `json:"route_label"`
	VendorModelID    *string            `json:"vendor_model_id"`
	ExecutionMode    seam.ExecutionMode `json:"execution_mode"`
	Label            string             `json:"label"`
}

// HostReadyStanding is the standing-conversation block of host ready.
type HostReadyStanding struct {
	StandingAgentID string `json:"standing_agent_id"`
	ConversationID  string `json:"conversation_id"`
	HeadID          string `json:"head_id"`
	Generation      int    `json:"generation"`
}

// HostReadyWorkCounts is the global-work summary carried by host ready.
type HostReadyWorkCounts struct {
	Running    int                    `json:"running"`
	Holds      int                    `json:"holds"`
	Errors     *int                   `json:"errors,omitempty"`
	Unobserved int                    `json:"unobserved"`
	Issues     []seam.GlobalWorkIssue `json:"issues,omitempty"`
}

// HostReadyTool is the safe, operator-facing part of a registered tool
// definition. Input schemas are deliberately omitted: they are provider
// protocol data, not an Admin policy surface, and may contain implementation
// detail that is not useful to the operator.
type HostReadyTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// HostReady is the gormlin.host.ready.v1 payload. The desktop may receive its
// saved-chat owners before the full host publishes on the same incarnation.
type HostReady struct {
	// ChatOnly marks first publication while provider and other owners are still composing.
	ChatOnly             bool                         `json:"chat_only,omitempty"`
	HostIncarnation      string                       `json:"host_incarnation,omitempty"`
	ImageImportAvailable bool                         `json:"image_import_available"`
	Endpoint             *seam.SurfaceEndpoint        `json:"endpoint,omitempty"`
	StandingRoute        *seam.StandingRoute          `json:"standing_route,omitempty"`
	Attachment           *seam.ConversationAttachment `json:"attachment,omitempty"`
	Schema               string                       `json:"schema"`
	ConfigRevision       uint64                       `json:"config_revision"`
	WorkspaceRoot        string                       `json:"workspace_root"`
	WorkspaceSource      string                       `json:"workspace_source"`
	Bindings             []HostReadyBinding           `json:"bindings"`
	Standing             HostReadyStanding            `json:"standing"`
	GlobalWorkCounts     *HostReadyWorkCounts         `json:"global_work_counts,omitempty"`
	RegisteredTools      []HostReadyTool              `json:"registered_tools"`
	// ToolFace is the Palace tool face's own state (read by Admin):
	// enabled state, the address it ACTUALLY bound,
	// exposed families, hook state and the cause when a configured face is not
	// serving. Nil means no face was configured, which the Admin row shows as
	// unconfigured rather than as a failure. This is the legacy single member:
	// the FIRST face's state, kept until the page reads ToolFaces.
	ToolFace *seam.FaceState `json:"tool_face,omitempty"`
	// ToolFaces is every Palace tool face's state in configured order, at
	// host-ready time; internal/toolface's FaceSet.States() is the live read.
	ToolFaces []seam.FaceState `json:"tool_faces,omitempty"`
}

// ConfigFileOutcome is how one observed gormlin.json occurrence ended.
type ConfigFileOutcome string

const (
	ConfigFileApplied          ConfigFileOutcome = "applied"
	ConfigFilePartiallyApplied ConfigFileOutcome = "partially_applied"
	ConfigFileNotApplied       ConfigFileOutcome = "not_applied"
	ConfigFileRejected         ConfigFileOutcome = "rejected"
	ConfigFileUnreadable       ConfigFileOutcome = "unreadable"
	ConfigFileWaiting          ConfigFileOutcome = "waiting"
	ConfigFileAbsent           ConfigFileOutcome = "absent"
	ConfigFileCurrent          ConfigFileOutcome = "current"
)

// ConfigFileStatus is the operator-facing result of the latest observed
// gormlin.json occurrence. It names keys and reasons, never values.
type ConfigFileStatus struct {
	Sequence   uint64             `json:"sequence"`
	Path       string             `json:"path"`
	ObservedAt time.Time          `json:"observed_at"`
	FileDigest string             `json:"file_digest,omitempty"`
	Outcome    ConfigFileOutcome  `json:"outcome"`
	Revision   *uint64            `json:"revision,omitempty"`
	CommandID  string             `json:"command_id,omitempty"`
	Applied    []string           `json:"applied_keys"`
	Skipped    []config.FileIssue `json:"skipped"`
	Message    string             `json:"message"`
}

const (
	SchemaShellContextMenuNotice  = "shell.context_menu.notice"
	SchemaShellContextMenuCommand = "shell.context_menu.command"
)

// ContextMenuNoticeCause says why the shell could not show a menu entry.
type ContextMenuNoticeCause string

const (
	ContextMenuSurfaceMissing       ContextMenuNoticeCause = "surface_missing"
	ContextMenuSurfaceStale         ContextMenuNoticeCause = "surface_stale"
	ContextMenuItemAddFailed        ContextMenuNoticeCause = "menu_item_add_failed"
	ContextMenuModelUnavailable     ContextMenuNoticeCause = "menu_model_unavailable"
	ContextMenuImageSaveUnavailable ContextMenuNoticeCause = "image_save_unavailable"
)

// ShellContextMenuNotice is the shell.context_menu.notice event.
type ShellContextMenuNotice struct {
	Cause ContextMenuNoticeCause `json:"cause"`
}

// ShellContextMenuCommand is the shell.context_menu.command event: the
// operator picked the menu entry at Index of the menu identified by Token.
type ShellContextMenuCommand struct {
	Token int64 `json:"token"`
	Index int   `json:"index"`
}

// WindowControlAction is one of the titlebar's window-state observations/actions.
// Declared here (not an enum reused from internal/shell) so the bridge names its
// own wire vocabulary and never imports the shell package just to spell them.
//
// WindowActionBeginMove is retained for a page-initiated drag request on the
// frameless Windows CEF window. CEF's native window owns the move loop.
type WindowControlAction string

const (
	WindowActionReadState WindowControlAction = "read-state"
	WindowActionMinimize  WindowControlAction = "minimize"
	WindowActionMaximize  WindowControlAction = "maximize"
	WindowActionRestore   WindowControlAction = "restore"
	WindowActionClose     WindowControlAction = "close"
	WindowActionBeginMove WindowControlAction = "begin-move"
)

// WindowObservedState is what Windows reported after the action, read back
// from the window and never inferred from the request.
type WindowObservedState string

const (
	WindowStateNormal      WindowObservedState = "normal"
	WindowStateMinimized   WindowObservedState = "minimized"
	WindowStateMaximized   WindowObservedState = "maximized"
	WindowStateClosed      WindowObservedState = "closed"
	WindowStateHidden      WindowObservedState = "hidden"
	WindowStateFailed      WindowObservedState = "failed"
	WindowStateUnavailable WindowObservedState = "unavailable"
	WindowStateUnsupported WindowObservedState = "unsupported"
)

// WindowControlEvent is one decoded gormlin.window.control.v1 command payload.
type WindowControlEvent struct {
	Action WindowControlAction `json:"action"`
}

// WindowControlReply is the reply to a window control command.
type WindowControlReply struct {
	Action        WindowControlAction `json:"action"`
	ObservedState WindowObservedState `json:"observed_state"`
}

// EnvelopeKind is the transport lane of a bridge envelope.
type EnvelopeKind string

const (
	EnvelopeCommand EnvelopeKind = "command"
	EnvelopeEvent   EnvelopeKind = "event"
	EnvelopeQuery   EnvelopeKind = "query"
	EnvelopeReply   EnvelopeKind = "reply"
)

// BridgeErrorPayload is the body of gormlin.bridge.error.v1: the router's
// refusal envelope, owned by the bridge layer rather than a conversation surface.
type BridgeErrorPayload struct {
	Code    seam.Code `json:"code"`
	Message string    `json:"message"`
	// CauseType is the additive optional refusal classification of the
	// 2026-09-21 wire-contract amendment. It is a closed seam.RefusalCause or
	// absent; Wire() drops anything unregistered so the field can never become
	// free text at this boundary.
	CauseType seam.RefusalCause `json:"cause_type,omitempty"`
	// CauseDetail is the producer's own typed cause for a code that covers
	// several states. ERR-ORPHAN-HELD is the only user today: the code names
	// the whole owner-recovery family, so the page and the log need the
	// conversation journal's exact hold cause (dispatch_missing,
	// attachment_target_mismatch, competing_dispatch, native_candidate_required,
	// ...) to tell a correct "there is nothing to release" from a coordination
	// fault. Host-generated, bounded to [a-z0-9_]; never page-supplied text.
	CauseDetail       string       `json:"cause_detail,omitempty"`
	CorrelationID     string       `json:"correlation_id"`
	SchemaVersionSeen string       `json:"schema_version_seen"`
	KindSeen          EnvelopeKind `json:"kind_seen"`
}

const (
	SchemaConfigFileStatus = "gormlin.config.file.status.v1"
	SchemaHostReady        = "gormlin.host.ready.v1"
)
