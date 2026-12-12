package seam

import "time"

// BrowserTab is host-owned session state. It identifies a live native target
// without exposing the native handle or allowing page content to author it.
type BrowserTab struct {
	ID      string `json:"id"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Loading bool   `json:"loading"`
	Pinned  bool   `json:"pinned"`
	// RestoreBasis is set only on tabs headed for or read from the saved layout;
	// see layoutfile.Tab. Never sent to the page.
	RestoreBasis string `json:"-"`
	// ClosedAt and CloseCause are set only on recently closed tabs headed for
	// or read from the saved layout; see layoutfile.ClosedTab. Never sent to
	// the page.
	ClosedAt   time.Time `json:"-"`
	CloseCause string    `json:"-"`
	// Secure marks a tab in the in-memory secure profile; it is fixed at
	// creation and a secure tab is never saved with the layout.
	Secure bool `json:"secure,omitempty"`
	// Private identifies an off-the-record page. Its agent policy is tab-local.
	Private             bool `json:"private,omitempty"`
	AgentReadable       bool `json:"agent_readable,omitempty"`
	PrivatePopupBlocked bool `json:"private_popup_blocked,omitempty"`
	// CaptureWithheld is the sentence the page shows in place of a secure tab's
	// content while its window cannot be protected from screen capture; empty
	// when the content is shown. Not saved with the layout.
	CaptureWithheld string `json:"capture_withheld,omitempty"`
	// ZoomPercent is the tab's current page zoom as the browser reports it
	// (100 = unzoomed; absent until observed). Not saved with the layout.
	ZoomPercent int `json:"zoom_percent,omitempty"`
	// FaviconURL is a small shell-local reference to the browser-fetched image;
	// empty until fetched or when the page has none. The
	// page-reported address never reaches the shell. Not saved with the layout.
	FaviconURL string `json:"favicon_url,omitempty"`
	// Bookmarked says the tab's address has a bookmark anywhere in the
	// bookmarks database, not only in the loaded list. The host reads it from
	// the store after the address changes; a secure tab is never bookmarked.
	// Not saved with the layout.
	Bookmarked bool `json:"bookmarked,omitempty"`
}

// BrowserHistoryEntry is an observed navigation address/title pair. The host
// records it only after receiving native address/title evidence.
type BrowserHistoryEntry struct {
	ID         string    `json:"id"`
	URL        string    `json:"url"`
	Title      string    `json:"title"`
	ObservedAt time.Time `json:"observed_at"`
	// StandingAgentID and OperationID name the agent, and its operation, that
	// held the browser's input when the visit was observed: the agent was
	// browsing on its own. Both are empty for a visit made while a person held
	// the input, and for entries saved before visits were attributed.
	StandingAgentID OpaqueID `json:"standing_agent_id,omitempty"`
	OperationID     OpaqueID `json:"operation_id,omitempty"`
}

// BrowserBookmark is explicit operator state. A bookmark is created only by
// the browser bookmark command against the displayed target URL.
type BrowserBookmark struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

// BrowserAnswerReference binds a Browser answer tab to a retained conversation
// operation and the native page that supplied its observed URL.
type BrowserAnswerReference struct {
	ID             string    `json:"id"`
	TabID          string    `json:"tab_id"`
	ConversationID string    `json:"conversation_id"`
	RequestID      string    `json:"request_id"`
	OperationID    string    `json:"operation_id"`
	ObservedURL    string    `json:"observed_url"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}
