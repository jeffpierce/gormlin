package seam

// Wire types for the shell and browser surfaces whose TypeScript is generated
// by tools/wiregen: clipboard, native app zoom, permission grants and the
// browser Extensions panel. The bridge routes decode and encode these exact
// types; there is no second hand-written copy on the page.

const (
	SchemaClipboardRequest  = "gormlin.clipboard.request.v1"
	SchemaClipboardResult   = "gormlin.clipboard.result.v1"
	SchemaClipboardOutcome  = "gormlin.clipboard.outcome.v1"
	SchemaShellZoom         = "gormlin.shell.zoom.v1"
	SchemaPermissionGrants  = "gormlin.permission.grants.v1"
	SchemaPermissionRevoke  = "gormlin.permission.revoke.v1"
	SchemaBrowserExtensions = "gormlin.browser.extensions.v1"
)

// ClipboardAction is the closed set of shell clipboard actions.
type ClipboardAction string

const (
	ClipboardCopyImage ClipboardAction = "copy_image"
	ClipboardCopyText  ClipboardAction = "copy_text"
)

// ClipboardOutcomeKind is whether the page's clipboard write worked.
type ClipboardOutcomeKind string

const (
	ClipboardOutcomeOK     ClipboardOutcomeKind = "ok"
	ClipboardOutcomeFailed ClipboardOutcomeKind = "failed"
)

// ClipboardCause is the closed set of causes a page may report for a failed
// write. The host accepts nothing outside it.
type ClipboardCause string

const (
	ClipboardCauseNotAllowed     ClipboardCause = "NotAllowedError"
	ClipboardCauseSecurity       ClipboardCause = "SecurityError"
	ClipboardCauseData           ClipboardCause = "DataError"
	ClipboardCauseType           ClipboardCause = "TypeError"
	ClipboardCauseInvalidState   ClipboardCause = "InvalidStateError"
	ClipboardCauseAbort          ClipboardCause = "AbortError"
	ClipboardCauseTimeout        ClipboardCause = "TimeoutError"
	ClipboardCauseUnknown        ClipboardCause = "UnknownError"
	ClipboardCauseClipboard      ClipboardCause = "ClipboardError"
	ClipboardCauseAPIUnavailable ClipboardCause = "clipboard_api_unavailable"
	ClipboardCauseWriteFailed    ClipboardCause = "clipboard_write_failed"
)

// ClipboardResultCommand is the page's report of one clipboard write.
type ClipboardResultCommand struct {
	RequestID string               `json:"request_id"`
	Action    ClipboardAction      `json:"action"`
	Outcome   ClipboardOutcomeKind `json:"outcome"`
	Cause     ClipboardCause       `json:"cause,omitempty"`
}

// ClipboardResultReply acknowledges a recorded result.
type ClipboardResultReply struct {
	RequestID string               `json:"request_id"`
	Action    ClipboardAction      `json:"action"`
	Outcome   ClipboardOutcomeKind `json:"outcome"`
	Accepted  bool                 `json:"accepted"`
}

// ClipboardRequestEvent asks the shell page to write one item to the clipboard.
type ClipboardRequestEvent struct {
	RequestID string          `json:"request_id"`
	Action    ClipboardAction `json:"action"`
	Src       string          `json:"src,omitempty"`
	Text      string          `json:"text,omitempty"`
}

// ClipboardOutcomeEvent carries a browser-content write result to the shell.
// Cause is open: browser-side effects report their own causes.
type ClipboardOutcomeEvent struct {
	Action  ClipboardAction `json:"action"`
	Outcome string          `json:"outcome"`
	Cause   string          `json:"cause"`
}

// ShellZoomAction is the closed set of native app zoom operations.
type ShellZoomAction string

const (
	ShellZoomObserve ShellZoomAction = "observe"
	ShellZoomIn      ShellZoomAction = "in"
	ShellZoomOut     ShellZoomAction = "out"
	ShellZoomReset   ShellZoomAction = "reset"
	ShellZoomRestore ShellZoomAction = "restore"
)

// ShellZoomOutcome says whether the host only looked or changed the zoom.
type ShellZoomOutcome string

const (
	ShellZoomObserved ShellZoomOutcome = "observed"
	ShellZoomApplied  ShellZoomOutcome = "applied"
)

type ShellZoomRequest struct {
	Action ShellZoomAction `json:"action"`
	Level  *float64        `json:"level,omitempty"`
}

type ShellZoomReply struct {
	Action          ShellZoomAction  `json:"action"`
	Outcome         ShellZoomOutcome `json:"outcome"`
	Level           float64          `json:"level"`
	DefaultLevel    float64          `json:"default_level"`
	Factor          float64          `json:"factor"`
	ProjectionEpoch string           `json:"projection_epoch"`
}

// PermissionRevokeCommand names the one grant to revoke.
type PermissionRevokeCommand struct {
	GrantID string `json:"grant_id"`
}

// PermissionGrant is one live conversation grant.
type PermissionGrant struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversation_id"`
	Agent          string `json:"agent"`
	Subject        string `json:"subject"`
	Scope          string `json:"scope"`
	GrantedAt      string `json:"granted_at"`
}

// PermissionGrantsReply is the live grant table; both the read and the revoke answer with it.
type PermissionGrantsReply struct {
	Grants []PermissionGrant `json:"grants"`
}

// BrowserExtensionsAction is the closed set of Extensions panel operations.
type BrowserExtensionsAction string

const (
	BrowserExtensionsList        BrowserExtensionsAction = "list"
	BrowserExtensionsPickFolder  BrowserExtensionsAction = "pick_folder"
	BrowserExtensionsInstall     BrowserExtensionsAction = "install"
	BrowserExtensionsSetEnabled  BrowserExtensionsAction = "set_enabled"
	BrowserExtensionsRemove      BrowserExtensionsAction = "remove"
	BrowserExtensionsOpenOptions BrowserExtensionsAction = "open_options"
)

// BrowserExtensionsCommand is one Extensions panel request.
type BrowserExtensionsCommand struct {
	Action  BrowserExtensionsAction `json:"action"`
	Folder  string                  `json:"folder,omitempty"`
	ID      string                  `json:"id,omitempty"`
	Enabled *bool                   `json:"enabled,omitempty"`
}

// BrowserExtensionsListReply answers list with the full installed set.
type BrowserExtensionsListReply struct {
	Action     BrowserExtensionsAction `json:"action"`
	Extensions []BrowserExtension `json:"extensions"`
}

// BrowserExtensionsDoneReply answers every other action; which fields are
// present depends on the action (extension for install and set_enabled,
// folder or cancelled for pick_folder).
type BrowserExtensionsDoneReply struct {
	Action    BrowserExtensionsAction `json:"action"`
	Extension *BrowserExtension  `json:"extension,omitempty"`
	Folder    string                  `json:"folder,omitempty"`
	Cancelled bool                    `json:"cancelled,omitempty"`
}

// BrowserExtensionsEvent is the pushed full list.
type BrowserExtensionsEvent struct {
	Extensions []BrowserExtension `json:"extensions"`
}
