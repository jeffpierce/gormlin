package seam

// Wire types for the browser state event and the pieces of browser chrome
// state it carries. The bridge, the browser host and the generated TypeScript
// (tools/wiregen, surface "browser") all use these exact types.

const SchemaBrowserState = "gormlin.browser.state.v1"

// BrowserOwnerState is the closed set of input-owner states.
type BrowserOwnerState string

const (
	BrowserOwnerHuman       BrowserOwnerState = "human"
	BrowserOwnerAgent       BrowserOwnerState = "agent"
	BrowserOwnerTransition  BrowserOwnerState = "transition"
	BrowserOwnerUnavailable BrowserOwnerState = "unavailable"
)

// BrowserDownloadState is the closed set of download states.
type BrowserDownloadState string

const (
	BrowserDownloadAwaitingSaveAs BrowserDownloadState = "awaiting_save_as"
	BrowserDownloadInProgress     BrowserDownloadState = "in_progress"
	BrowserDownloadComplete       BrowserDownloadState = "complete"
	BrowserDownloadCancelled      BrowserDownloadState = "cancelled"
	BrowserDownloadInterrupted    BrowserDownloadState = "interrupted"
	// BrowserDownloadFailed: refused before saving anything because its folder
	// could not take it; Failure says why.
	BrowserDownloadFailed BrowserDownloadState = "failed"
)

// BrowserDownload is one download of this run. TotalBytes is -1 when the
// server did not say. Path is where the file is being saved: the Admin
// download folder or the system Downloads folder (empty only while a Save As
// dialog is still asking, or for a failed download).
type BrowserDownload struct {
	ID            uint32               `json:"id"`
	Name          string               `json:"name"`
	Path          string               `json:"path"`
	State         BrowserDownloadState `json:"state"`
	ReceivedBytes int64                `json:"received_bytes"`
	TotalBytes    int64                `json:"total_bytes"`
	Cancellable   bool                 `json:"cancellable"`
	// Paused marks an in-progress download the operator or Chromium paused.
	// The callback that cancels a download also pauses and resumes it, so
	// Cancellable says all three are available.
	Paused          bool `json:"paused"`
	InterruptReason int  `json:"interrupt_reason"`
	// Failure is set on a failed download: why it could not be saved, naming
	// the folder that was tried.
	Failure string `json:"failure,omitempty"`
}

// BrowserFind is the active tab's find-in-page result. It is absent when no
// search is running. Active is the 1-based current match, 0 when none.
type BrowserFind struct {
	Query  string `json:"query"`
	Count  int    `json:"count"`
	Active int    `json:"active"`
	Done   bool   `json:"done"`
	// Partial: the page holds only a part of its rows, and Count is that part's.
	// Searching: the rest is being searched. Unread: it was, without a match, and
	// not all of it could be read.
	Partial   bool `json:"partial"`
	Searching bool `json:"searching"`
	Unread    bool `json:"unread"`
}

// BrowserPagePermission is one page permission request waiting on the
// operator, anchored to its tab. Origin is scheme://host[:port]; Permissions
// are the stable names also used by stored rules.
type BrowserPagePermission struct {
	// Callback ownership and settings recovery are separate observations. In
	// particular, unknown/consumed never authorize replaying the old answer.
	CallbackState   string                     `json:"callback_state,omitempty"`
	RecoveryState   string                     `json:"recovery_state,omitempty"`
	RecoveryDetail  string                     `json:"recovery_detail,omitempty"`
	Scope           BrowserPagePermissionScope `json:"scope"`
	ContentRevision uint64                     `json:"content_revision"`
	ID              string                     `json:"id"`
	TabID           string                     `json:"tab_id"`
	Origin          string                     `json:"origin"`
	Permissions     []string                   `json:"permissions"`
	Media           bool                       `json:"media"`
	Popup           bool                       `json:"popup"`
	// App is set when the page asks to open another application: its name as
	// the operating system reports it. Permissions then holds one open_app_
	// name for the link's scheme.
	App string `json:"app,omitempty"`
	// SystemLocation is set on a location request when the operating system
	// will give the site no position even after Allow. SystemLocationSettings
	// is true when the host can open the system page that changes it.
	SystemLocation         BrowserSystemLocation `json:"system_location,omitempty"`
	SystemLocationSettings bool                  `json:"system_location_settings,omitempty"`
	// Secure: a secure page's request, shown in full. The shell marks it on
	// screen as it does a secure page's dialog (BrowserJSDialog.Secure).
	Secure bool `json:"secure,omitempty"`
}

// BrowserSystemLocation is why the operating system refuses page locations.
type BrowserSystemLocation string

const (
	// BrowserSystemLocationOff: switched off for apps in the system's settings.
	BrowserSystemLocationOff BrowserSystemLocation = "off"
	// BrowserSystemLocationNoService: no location service for apps is running.
	BrowserSystemLocationNoService BrowserSystemLocation = "no_service"
)

// BrowserJSDialogKind is the closed set of page JavaScript dialogs.
type BrowserJSDialogKind string

const (
	BrowserJSDialogAlert        BrowserJSDialogKind = "alert"
	BrowserJSDialogConfirm      BrowserJSDialogKind = "confirm"
	BrowserJSDialogPrompt       BrowserJSDialogKind = "prompt"
	BrowserJSDialogBeforeUnload BrowserJSDialogKind = "beforeunload"
)

// BrowserJSDialog is one page JavaScript dialog the page is blocked in,
// anchored to its tab (the opener tab for a popup). Origin is scheme://host[:port].
// Message is bounded; Truncated says the page sent more. DefaultText is the
// prompt's starting value. Reload marks a beforeunload raised by a reload. The
// operator answers with js_dialog_accept (Text carries a prompt's input) or
// js_dialog_dismiss.
type BrowserJSDialog struct {
	ID          string              `json:"id"`
	TabID       string              `json:"tab_id"`
	Kind        BrowserJSDialogKind `json:"kind"`
	Origin      string              `json:"origin"`
	Message     string              `json:"message"`
	Truncated   bool                `json:"truncated"`
	DefaultText string              `json:"default_text"`
	Popup       bool                `json:"popup"`
	Reload      bool                `json:"reload"`
	// ProtectionPending: a secure page's dialog whose screen-capture
	// protection is not proven yet. Message, DefaultText and Origin are empty
	// until it is; the shell shows generic words.
	ProtectionPending bool `json:"protection_pending,omitempty"`
	// Secure: Message, DefaultText or Origin is a secure page's own text. The
	// shell marks it on screen so it can report when none is left there
	// (gormlin.browser.secure_text.v1).
	Secure bool `json:"secure,omitempty"`
}

// BrowserPopup is one open page popup window and the tab that opened it. It
// is closed when that tab closes. URL is redacted; OpenerTabID is empty when
// the opener was itself not a Gormlin tab.
type BrowserPopup struct {
	ID          int64  `json:"id"`
	OpenerTabID string `json:"opener_tab_id"`
	URL         string `json:"url"`
	Title       string `json:"title"`
}

// BrowserKeyboardShortcut is the host's receipt for one chrome shortcut.
type BrowserKeyboardShortcut struct {
	ReceiptID  string `json:"receipt_id"`
	Key        string `json:"key"`
	Action     string `json:"action"`
	TargetID   string `json:"target_id"`
	Generation uint64 `json:"generation"`
	Outcome    string `json:"outcome"`
	ErrorCode  string `json:"error_code,omitempty"`
}

// BrowserStateEvent is gormlin.browser.state.v1: the whole browser state the
// host posts after every change. Error and Reason are absent when empty.
type BrowserStateEvent struct {
	SessionSave      *BrowserSessionSaveStatus `json:"session_save,omitempty"`
	Close            *BrowserCloseStatus       `json:"close,omitempty"`
	CloseRevision    uint64                    `json:"close_revision"`
	InputOwner       BrowserOwnership          `json:"input_owner"`
	Attached         bool                      `json:"attached"`
	TargetID         string                    `json:"target_id"`
	Generation       uint64                    `json:"generation"`
	URL              string                    `json:"url"`
	Title            string                    `json:"title"`
	Loading          bool                      `json:"loading"`
	CanGoBack        bool                      `json:"can_go_back"`
	CanGoForward     bool                      `json:"can_go_forward"`
	Observation      BrowserObservation        `json:"observation"`
	Navigation       *BrowserNavigationReceipt `json:"navigation"`
	KeyboardShortcut *BrowserKeyboardShortcut  `json:"keyboard_shortcut"`
	SourceProgress   *BrowserSourceProgress    `json:"source_progress"`
	Tabs             []BrowserTab              `json:"tabs"`
	ActiveTabID      string                    `json:"active_tab_id"`
	HistoryStatus    BrowserHistoryStatus      `json:"history_status"`
	History          []BrowserHistoryEntry     `json:"history"`
	Bookmarks        []BrowserBookmark         `json:"bookmarks"`
	Answers          []BrowserAnswerReference  `json:"answers"`
	// ExternalOpenSeq counts links the OS handed this host; the page shows the
	// Browser stage when it increases.
	ExternalOpenSeq uint64                  `json:"external_open_seq"`
	Downloads       []BrowserDownload       `json:"downloads"`
	Find            *BrowserFind            `json:"find"`
	PagePermissions []BrowserPagePermission `json:"page_permissions"`
	Popups          []BrowserPopup          `json:"popups"`
	JSDialogs       []BrowserJSDialog       `json:"js_dialogs"`
	PageRules       []PagePermissionRule    `json:"page_permission_rules"`
	Secure          *BrowserSecureStatus    `json:"secure,omitempty"`
	// SecureTextSeq numbers this post for gormlin.browser.secure_text.v1: the
	// shell reports the newest one it painted with none of a secure page's
	// text on screen, and the window stays out of screen capture until then.
	SecureTextSeq uint64 `json:"secure_text_seq,omitempty"`
	Error         string `json:"error,omitempty"`
	Reason        string `json:"reason,omitempty"`

	BlockPopupsInPrivateTabs bool `json:"block_popups_in_private_tabs,omitempty"`
}
