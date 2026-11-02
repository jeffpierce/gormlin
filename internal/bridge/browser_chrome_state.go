package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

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

type (
	BrowserZoom     = seam.BrowserZoom
	BrowserDownload = seam.BrowserDownload
	BrowserFind     = seam.BrowserFind
)
