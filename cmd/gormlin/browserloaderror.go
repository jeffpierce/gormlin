package main

import (
	"strings"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/neterr"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// The strip under the address bar reports the failure the committed document
// stands for. CEF calls OnLoadError without OnLoadStart for a failed
// navigation whose error page commits, and again with ERR_ABORTED for a
// provisional load that never commits (Stop, a replacing navigation, Chrome's
// suppressed auto-reload of an error page). That abort leaves the error page
// showing, so it does not replace the real failure; a new commit
// (EventLoadStart) or address clears both.

// loadErrorReport is one main-frame load error and what the tab now reports.
type loadErrorReport struct {
	tabID, decision string
	code, reported  int64
	failedURL       string
}

func (b *browserWiring) applyLoadErrorLocked(tab *browserTabState, ev cef.Event) loadErrorReport {
	code, failedURL := ev.LoadError.Code, ev.LoadError.URL
	r := loadErrorReport{tabID: tab.ID, code: code, failedURL: failedURL}
	// The error page stands at the failed address, as in Chrome, so a tab
	// restored to an unreachable site is not saved as about:blank. A
	// cancelled navigation (ERR_ABORTED) leaves the committed page.
	if code != netErrAborted && failedURL != "" {
		tab.URL = failedURL
		if ev.Handle == b.activeHandle {
			b.url = failedURL
		}
	}
	if code == netErrAborted && tab.LoadError != "" && tab.loadErrorCode != netErrAborted {
		r.decision, r.reported = "kept_committed_failure", tab.loadErrorCode
		return r
	}
	tab.LoadError, tab.loadErrorCode = boundedBrowserCause(failedURL, code), code
	r.decision, r.reported = "reported", code
	return r
}

func (b *browserWiring) logLoadError(ev cef.Event, r loadErrorReport) {
	b.log.Info("browser load error observed", "module", string(seam.ModuleBrowser),
		"handle", ev.Handle, "tab_id", r.tabID, "active", ev.Handle == b.activeHandle,
		"net_error", neterr.Text(int(r.code)), "target_url", shell.RedactNavigationURL(r.failedURL),
		"decision", r.decision, "reported_net_error", neterr.Text(int(r.reported)))
}

func boundedBrowserCause(failedURL string, code int64) string {
	value := "load failed: " + neterr.Text(int(code))
	if code == netErrAborted {
		value = "load cancelled: " + neterr.Text(int(code))
	}
	if failedURL != "" {
		value += " for " + failedURL
	}
	value = strings.TrimSpace(value)
	if len(value) > 256 {
		value = value[:256]
	}
	return value
}
