package bridge

// Browser chrome actions beyond navigation and tabs. Downloads cover only the
// downloads started in this run: CEF has no API to read Chromium's own
// download records.
const (
	BrowserActionReloadHard     = "reload_hard"
	BrowserActionCloseOtherTabs = "close_other_tabs"
	BrowserActionFind           = "find"
	BrowserActionStopFind       = "stop_find"
	BrowserActionDownloadOpen   = "download_open"
	BrowserActionDownloadShow   = "download_show"
	BrowserActionDownloadCancel = "download_cancel"
	BrowserActionDownloadClear  = "download_clear"
	BrowserActionDownloadPause  = "download_pause"
	BrowserActionDownloadResume = "download_resume"
	// Page zoom from the browser chrome, for when focus is in the chrome and
	// not the page. The page-focused chord reaches the same host code.
	BrowserActionPageZoomIn    = "page_zoom_in"
	BrowserActionPageZoomOut   = "page_zoom_out"
	BrowserActionPageZoomReset = "page_zoom_reset"
	// Library edits: the operator removes saved pages and visits. They touch
	// no page, so they do not need input ownership.
	BrowserActionBookmarkRemove = "bookmark_remove"
	BrowserActionHistoryRemove  = "history_remove"
	BrowserActionHistoryClear   = "history_clear"
)

// BrowserZoom is the page zoom the host last applied. ReceiptID changes with
// every zoom step, so a viewer can tell a new step from one it already showed.
type BrowserZoom struct {
	ReceiptID string `json:"receipt_id"`
	Percent   int    `json:"percent"`
}

// BrowserDownload is one download of this run. TotalBytes is -1 when the
// server did not say. Path is empty until the operator has chosen where to save.
type BrowserDownload struct {
	ID            uint32 `json:"id"`
	Name          string `json:"name"`
	Path          string `json:"path,omitempty"`
	State         string `json:"state"`
	ReceivedBytes int64  `json:"received_bytes"`
	TotalBytes    int64  `json:"total_bytes"`
	Cancellable   bool   `json:"cancellable"`
	// Paused marks an in-progress download the operator or Chromium paused.
	// The callback that cancels a download also pauses and resumes it, so
	// Cancellable says all three are available.
	Paused          bool `json:"paused"`
	InterruptReason int  `json:"interrupt_reason,omitempty"`
}

// BrowserFind is the active tab's find-in-page result. It is absent when no
// search is running. Active is the 1-based current match, 0 when none.
type BrowserFind struct {
	Query  string `json:"query"`
	Count  int    `json:"count"`
	Active int    `json:"active"`
	Done   bool   `json:"done"`
}
