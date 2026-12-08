package seam

const SchemaBrowserControl = "gormlin.browser.control.v1"

// BrowserControlOutcome is the closed set of outcomes a control reply reports.
type BrowserControlOutcome string

const (
	BrowserOutcomeIssued            BrowserControlOutcome = "issued"
	BrowserOutcomeAccepted          BrowserControlOutcome = "accepted"
	BrowserOutcomeEffectInterrupted BrowserControlOutcome = "effect_interrupted"
	BrowserOutcomeRejected          BrowserControlOutcome = "rejected"
	BrowserOutcomeObserved          BrowserControlOutcome = "observed"
)

// BrowserControlEvent is gormlin.browser.control.v1 from the page. The host
// validates every field again; the page's copy is never trusted. A control
// names no browser target or generation: it acts on the tab showing when it
// arrives (gormlin:189).
type BrowserControlEvent struct {
	RequestRevision         uint64               `json:"request_revision,omitempty"`
	SessionSaveRevision     *uint64              `json:"session_save_revision,omitempty"`
	SecureSessionGeneration string               `json:"secure_session_generation,omitempty"`
	Endpoint                SurfaceEndpoint      `json:"-"`
	Action                  BrowserControlAction `json:"action"`
	URL                     string               `json:"url,omitempty"`
	TabID                   string               `json:"tab_id,omitempty"`
	AgentReadable           *bool                `json:"agent_readable,omitempty"`
	Pinned                  *bool                `json:"pinned,omitempty"`
	ToIndex                 *int                 `json:"to_index,omitempty"`
	AnswerID                string               `json:"answer_id,omitempty"`
	ConversationID          string               `json:"conversation_id,omitempty"`
	RequestID               string               `json:"request_id,omitempty"`
	OperationID             string               `json:"operation_id,omitempty"`
	ObservedURL             string               `json:"observed_url,omitempty"`
	AnswerState             string               `json:"answer_state,omitempty"`
	DownloadID              *uint32              `json:"download_id,omitempty"`
	Origin                  string               `json:"origin,omitempty"`
	Permission              string               `json:"permission,omitempty"`
	Text                    string               `json:"text,omitempty"`
	Query                   string               `json:"query,omitempty"`
	Forward                 *bool                `json:"forward,omitempty"`
	FindNext                *bool                `json:"find_next,omitempty"`

	BlockPopupsInPrivateTabs *bool `json:"block_popups_in_private_tabs,omitempty"`
}

// BrowserControlResult is the reply to one control command.
type BrowserControlResult struct {
	SessionSave   *BrowserSessionSaveStatus `json:"session_save,omitempty"`
	Close         *BrowserCloseStatus       `json:"close,omitempty"`
	CloseRevision uint64                    `json:"close_revision"`
	InputOwner    BrowserOwnership          `json:"input_owner"`
	Action        BrowserControlAction      `json:"action"`
	Observation   BrowserObservation        `json:"observation"`
	Navigation    *BrowserNavigationReceipt `json:"navigation,omitempty"`
	Outcome       BrowserControlOutcome     `json:"outcome"`
	ErrorCode     string                    `json:"error_code,omitempty"`
	TargetID      string                    `json:"target_id"`
	Generation    uint64                    `json:"generation"`
	Attached      bool                      `json:"attached"`
	URL           string                    `json:"url,omitempty"`
	Title         string                    `json:"title,omitempty"`
	Loading       bool                      `json:"loading"`
	CanGoBack     bool                      `json:"can_go_back"`
	CanGoForward  bool                      `json:"can_go_forward"`
	Error         string                    `json:"error,omitempty"`
	Tabs          []BrowserTab              `json:"tabs,omitempty"`
	ActiveTabID   string                    `json:"active_tab_id,omitempty"`
	HistoryStatus BrowserHistoryStatus      `json:"history_status"`
	History       []BrowserHistoryEntry     `json:"history,omitempty"`
	Bookmarks     []BrowserBookmark         `json:"bookmarks,omitempty"`
	Answers       []BrowserAnswerReference  `json:"answers,omitempty"`
	AnswerPalace  *BrowserAnswerPalaceSave  `json:"answer_palace,omitempty"`
	AnswerPrime   *BrowserAnswerPrimeState  `json:"answer_prime,omitempty"`
	Keyboard      *BrowserKeyboardShortcut  `json:"keyboard_shortcut,omitempty"`
	Downloads     []BrowserDownload         `json:"downloads,omitempty"`
	Find          *BrowserFind              `json:"find,omitempty"`
	// PagePermissions are requests waiting on the operator; Popups are open
	// page popup windows; PagePermissionRules are the stored decisions.
	PagePermissions []BrowserPagePermission `json:"page_permissions,omitempty"`
	Popups          []BrowserPopup          `json:"popups,omitempty"`
	JSDialogs       []BrowserJSDialog       `json:"js_dialogs,omitempty"`
	// SecureTextSeq numbers this reply's state as BrowserStateEvent's does.
	SecureTextSeq       uint64               `json:"secure_text_seq,omitempty"`
	PagePermissionRules []PagePermissionRule `json:"page_permission_rules,omitempty"`
	// SourceProgress is absent until the host has observed a qualified page
	// read by an accepted operation against this exact target/generation.
	SourceProgress *BrowserSourceProgress `json:"source_progress,omitempty"`
	Secure         *BrowserSecureStatus   `json:"secure,omitempty"`

	BlockPopupsInPrivateTabs bool `json:"block_popups_in_private_tabs,omitempty"`
}
