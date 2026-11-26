package main

// browsersecure_guard.go -- the agent and host refusals for secure tabs. A
// secure tab's page content, pixels, structure, URL, title and form data never
// reach an agent, a store or a capture. One predicate (tabIsSecure and friends)
// answers "is this tab secure", and every refusal writes one receipt,
// browser.secure.refused, carrying the origin only.

import (
	"context"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

const (
	causeSecureAgentRefused   = browsertools.CodeSecureTabAgentRefused
	causeSecureStoreRefused   = "secure_tab_store_refused"
	causeSecureCaptureRefused = "secure_tab_capture_refused"
)

// secureOrigin reduces a URL to scheme://host[:port], lower case, through the
// one origin definition (internal/browser/origin). Path, query, fragment and
// userinfo never appear.
func secureOrigin(raw string) string { return origin.Of(raw) }

// logSecureRefused writes the one receipt for a refusal at its decision point.
func (b *browserWiring) logSecureRefused(ctx context.Context, feature, cause, rawURL string) {
	execution := tools.ExecutionContextFrom(ctx)
	b.log.Info("browser.secure.refused", "module", string(seam.ModuleBrowser), "receipt", true,
		"feature", feature, "cause", cause, "origin", secureOrigin(rawURL),
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID)
}

// secureTabByIDLocked finds a tab by its id. Caller holds b.mu.
func (b *browserWiring) secureTabByIDLocked(tabID string) *browserTabState {
	for _, tab := range b.tabs {
		if tab.ID == tabID {
			return tab
		}
	}
	return nil
}

// activeTabSecure reports whether the active tab is secure, with its URL for the
// origin in the receipt.
func (b *browserWiring) activeTabSecure() (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tab := b.activeTabLocked()
	if tab == nil || !tab.Secure {
		return false, ""
	}
	return true, tab.URL
}

// handleSecure reports whether the tab behind a native handle is secure.
func (b *browserWiring) handleSecure(handle cef.Handle) (bool, string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	tab := b.tabs[handle]
	if tab == nil || !tab.Secure {
		return false, ""
	}
	return true, tab.URL
}

// anySecureTab reports whether any open tab is secure.
func (b *browserWiring) anySecureTab() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tab := range b.tabs {
		if tab.Secure {
			return true
		}
	}
	return false
}

// guardAgentTarget is the browser family's GuardTarget. An action naming a tab
// (switch_tab, close_tab) is judged by that tab; every other action acts on the
// active tab and is judged by it, so an agent is refused rather than quietly
// redirected to another tab.
func (b *browserWiring) guardAgentTarget(ctx context.Context, action, tabID string) error {
	var secure bool
	var rawURL string
	if (action == "switch_tab" || action == "close_tab") && tabID != "" {
		b.mu.Lock()
		if tab := b.secureTabByIDLocked(tabID); tab != nil && tab.Secure {
			secure, rawURL = true, tab.URL
		}
		b.mu.Unlock()
	} else {
		secure, rawURL = b.activeTabSecure()
	}
	if !secure {
		return nil
	}
	b.logSecureRefused(ctx, "browser."+action, causeSecureAgentRefused, rawURL)
	return browsertools.SecureRefusal(action)
}

// guardHandleRead is the second line behind guardAgentTarget: a native read,
// capture or input on a handle that turned out secure (the active tab changed
// between the dispatch check and the native call) is refused here.
func (b *browserWiring) guardHandleRead(ctx context.Context, feature string, handle cef.Handle) error {
	if secure, rawURL := b.handleSecure(handle); secure {
		b.logSecureRefused(ctx, feature, causeSecureAgentRefused, rawURL)
		return browsertools.SecureRefusal(feature)
	}
	return nil
}

// refuseSecureStore refuses a save that would put a secure tab's page data on
// disk. It reports whether it refused.
func (b *browserWiring) refuseSecureStore(ctx context.Context, feature string, tab *browserTabState) bool {
	if tab == nil || !tab.Secure {
		return false
	}
	b.logSecureRefused(ctx, feature, causeSecureStoreRefused, tab.URL)
	return true
}

// persistableTabs drops secure tabs from a tab list headed for the saved layout,
// and reports whether the active id named one (it then saves as no active tab).
func persistableTabs(tabs []seam.BrowserTab, activeID string) ([]seam.BrowserTab, string) {
	kept := make([]seam.BrowserTab, 0, len(tabs))
	for _, tab := range tabs {
		if tab.Secure || tab.Private {
			if tab.ID == activeID {
				activeID = ""
			}
			continue
		}
		kept = append(kept, tab)
	}
	return kept, activeID
}

// secureWebMCPSink drops every page message from a secure tab before the WebMCP
// service can register its tools or write a discovery document for its origin.
// The other sink methods only settle calls and contexts, so they pass through.
type secureWebMCPSink struct {
	seam.WebMCPPageSink
	b *browserWiring
}

func (s secureWebMCPSink) PageMessage(msg seam.WebMCPPageMessage) {
	if secure, rawURL := s.b.handleSecure(cef.Handle(msg.Handle)); secure {
		s.b.logSecureRefused(context.Background(), "webmcp", causeSecureAgentRefused, rawURL)
		return
	}
	check, err := s.b.beginPrivateRead(context.Background(), "browser.webmcp_page_message", cef.Handle(msg.Handle))
	if err != nil || check != nil && check() != nil {
		return
	}
	s.WebMCPPageSink.PageMessage(msg)
}
