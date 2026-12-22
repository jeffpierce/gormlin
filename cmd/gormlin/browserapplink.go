package main

import (
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/applink"
	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page's link to another application (linear://, mailto:, zoommtg://) is a
// page permission: the site asks to open an application. A link the page opens
// in a new tab or window is asked on the opener's tab, and no tab or window is
// created for it (EventAppLink with NewWindow). When the operating
// system has an application registered for the scheme, the tab shows the same
// prompt as any other permission (open once, always, never, not now) and the
// decision is stored per site and scheme by the same rules. When none is
// registered nothing is shown and the page carries on as a web page.

// appLinkIDBase keeps app-link prompt ids apart from CEF's permission request
// ids, which count up from 1 in the shim.
const appLinkIDBase = uint64(1) << 62

var appLinkSeq atomic.Uint64

// appLinkLookups bounds concurrent operating-system lookups: a page that
// fires links in a loop is dropped with a receipt once four are in flight.
var appLinkLookups = make(chan struct{}, 4)

// appLinkPermission preserves the canonical scheme exactly. Configuration
// owns validation and legacy-key classification for every settings source.
func appLinkPermission(scheme string) (string, bool) {
	return config.AppLinkPermissionName(scheme)
}

func (b *browserWiring) logAppLink(decision string, handle cef.Handle, scheme string, link cef.AppLinkRequest, args ...any) {
	b.log.Info("browser app link observed", append([]any{"module", string(seam.ModuleBrowser), "receipt", true,
		"handle", handle, "scheme", scheme, "user_gesture", link.UserGesture, "main_frame", link.MainFrame,
		"new_window", link.NewWindow, "browser_id", link.BrowserID, "popup_history", link.PopupHistory,
		"decision", decision}, args...)...)
}

func (b *browserWiring) observeAppLink(ev cef.Event) {
	handle := b.appLinkAnchor(ev) // a blank popup's link is its opener's (browserapplink_popup.go)
	scheme, ok := applink.Scheme(ev.AppLink.URL)
	if !ok {
		b.logAppLink("not_offered", handle, "", ev.AppLink, "cause", "scheme_not_a_link_scheme")
		return
	}
	if !b.pagePermissionProfileCurrent(ev.AppLink.Profile) {
		b.logAppLink("not_offered", handle, scheme, ev.AppLink, "cause", "requesting_profile_unavailable")
		return
	}
	select {
	case appLinkLookups <- struct{}{}:
		b.startBrowserSettlement(func() {
			defer func() { <-appLinkLookups }()
			b.offerAppLink(handle, ev.AppLink, scheme)
		})
	default:
		b.logAppLink("not_offered", handle, scheme, ev.AppLink, "cause", "lookups_in_flight", "limit", cap(appLinkLookups))
	}
}

// offerAppLink asks the operating system for the scheme's application and
// applies the stored rule or queues the prompt. It runs off the event route:
// the Linux lookup runs a program.
func (b *browserWiring) offerAppLink(handle cef.Handle, link cef.AppLinkRequest, scheme string) {
	b.mu.Lock()
	tabID, pageURL := "", ""
	if tab := b.tabs[handle]; tab != nil {
		tabID, pageURL = tab.ID, tab.URL
	}
	b.mu.Unlock()
	if tabID == "" {
		b.logAppLink("not_offered", handle, scheme, link, "cause", "no_tab_to_anchor")
		return
	}
	origin, ok := canonicalPageOrigin(pageURL)
	if !ok {
		b.logAppLink("not_offered", handle, scheme, link, "cause", "origin_unusable", "tab_id", tabID)
		return
	}
	permission, ok := appLinkPermission(scheme)
	if !ok {
		b.logAppLink("not_offered", handle, scheme, link, "cause", "scheme_too_long", "tab_id", tabID, "origin", origin)
		return
	}
	if len(link.URL) > applink.MaxURLBytes {
		b.logAppLink("not_offered", handle, scheme, link, "cause", "url_too_long", "tab_id", tabID, "origin", origin,
			"url_bytes", len(link.URL), "limit", applink.MaxURLBytes)
		return
	}
	started := time.Now()
	app, found, err := applink.Handler(scheme)
	lookupMS := time.Since(started).Milliseconds()
	if err != nil {
		b.log.Warn("browser app link lookup failed", "effect", "application_not_offered", "module", string(seam.ModuleBrowser),
			"receipt", true, "handle", handle, "tab_id", tabID, "origin", origin, "scheme", scheme, "lookup_ms", lookupMS, "error", err.Error())
		return
	}
	if !found {
		b.logAppLink("no_application", handle, scheme, link, "tab_id", tabID, "origin", origin, "lookup_ms", lookupMS)
		return
	}
	switch verdict, detail := b.pagePermissionVerdict(link.Profile, origin, []string{permission}); verdict {
	case "allow":
		b.logAppLink("stored_allow", handle, scheme, link, "tab_id", tabID, "origin", origin, "app", app, "lookup_ms", lookupMS)
		p := pendingPagePrompt{handle: handle, appLink: link.URL, profile: link.Profile,
			prompt: bridge.BrowserPagePermission{TabID: tabID, Origin: origin, Permissions: []string{permission}, App: app}}
		_, _ = b.openAppLinkCurrent(p, cef.ChromiumKeepsAllow, false, "stored_rule")
	case "block":
		b.logAppLink("stored_block", handle, scheme, link, "tab_id", tabID, "origin", origin, "app", app, "lookup_ms", lookupMS)
	case "invalid":
		b.logAppLink("not_offered", handle, scheme, link, "cause", "stored_rule_invalid:"+detail, "tab_id", tabID, "origin", origin)
	default:
		b.queueAppLinkPrompt(handle, tabID, origin, permission, scheme, app, link, lookupMS)
	}
}

// queueAppLinkPrompt shows the prompt on the tab. A tab holds one prompt per
// scheme: a repeated link replaces the address the pending prompt opens.
func (b *browserWiring) queueAppLinkPrompt(handle cef.Handle, tabID, origin, permission, scheme, app string, link cef.AppLinkRequest, lookupMS int64) {
	if !b.pagePermissionProfileCurrent(link.Profile) {
		return
	}
	b.mu.Lock()
	if b.tabs[handle] == nil {
		b.mu.Unlock()
		b.logAppLink("not_offered", handle, scheme, link, "cause", "tab_closed_during_lookup", "tab_id", tabID)
		return
	}
	popupID := 0
	if link.PopupHistory != cef.PopupHistoryBlank && b.popupLocked(int64(link.BrowserID)) != nil {
		popupID = link.BrowserID // the popup window's own link; a blank popup's is its opener's
	}
	for i := range b.pageAccess.prompts {
		p := &b.pageAccess.prompts[i]
		if p.appLink != "" && p.handle == handle && p.profile == link.Profile && p.prompt.Origin == origin && len(p.prompt.Permissions) == 1 && p.prompt.Permissions[0] == permission && !p.deciding {
			// Publish one immutable label/scheme/destination snapshot. A response
			// to the previous rendered revision cannot authorize this replacement.
			previousID := p.requestID
			id, revision := appLinkIDBase+appLinkSeq.Add(1), p.prompt.ContentRevision+1
			*p = pendingPagePrompt{requestID: id, handle: handle, popupID: popupID, asked: time.Now(), appLink: link.URL, profile: link.Profile,
				prompt: bridge.BrowserPagePermission{ID: strconv.FormatUint(id, 10), TabID: tabID, Origin: origin,
					Permissions: []string{permission}, App: app, Scope: pagePermissionScope(link.Profile), ContentRevision: revision}}
			b.mu.Unlock()
			b.logAppLink("pending_prompt_updated", handle, scheme, link, "tab_id", tabID, "origin", origin, "app", app, "request_id", id, "replaced_request_id", previousID, "content_revision", revision)
			b.postState()
			return
		}
	}
	if len(b.pageAccess.prompts) >= maxPagePrompts {
		b.mu.Unlock()
		b.logAppLink("not_offered", handle, scheme, link, "cause", "too_many_pending", "tab_id", tabID, "origin", origin, "limit", maxPagePrompts)
		return
	}
	id := appLinkIDBase + appLinkSeq.Add(1)
	b.pageAccess.prompts = append(b.pageAccess.prompts, pendingPagePrompt{requestID: id, handle: handle, popupID: popupID, asked: time.Now(), appLink: link.URL, profile: link.Profile,
		prompt: bridge.BrowserPagePermission{ID: strconv.FormatUint(id, 10), TabID: tabID, Origin: origin,
			Permissions: []string{permission}, App: app, Scope: pagePermissionScope(link.Profile), ContentRevision: 1}})
	b.mu.Unlock()
	b.logAppLink("awaiting_operator", handle, scheme, link, "tab_id", tabID, "origin", origin, "app", app, "request_id", id, "lookup_ms", lookupMS)
	b.postState()
}

// openAppLink hands the address to the operating system. source is who
// decided: operator or stored_rule.
func (b *browserWiring) openAppLink(handle cef.Handle, scheme, app, origin, rawURL, source string) error {
	started := time.Now()
	err := applink.Open(rawURL)
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "handle", handle, "origin", origin,
		"scheme", scheme, "app", app, "source", source, "open_ms", time.Since(started).Milliseconds()}
	if err != nil {
		// Helpers can echo the private destination, and an error after start
		// cannot establish that no application effect occurred.
		b.log.Warn("browser app link handoff unconfirmed", append(args, "effect", "application_delivery_unconfirmed", "cause", "os_handoff_error")...)
		return err
	}
	b.log.Info("browser app link handed to operating system", append(args, "application_delivery", "unconfirmed")...)
	return nil
}

// resolvePagePrompt carries a decided prompt to its effect: CEF's held
// callback for a page permission, the operating system for an app link. The
// first result is the error_code the reply carries on failure.
func (b *browserWiring) resolvePagePrompt(p pendingPagePrompt, d cef.PagePermissionDecision, keep cef.ChromiumKeeps, settle func(bool)) (string, error) {
	if p.appLink == "" {
		return "page_permission_changed", fmt.Errorf("native callbacks require their exact retained operation owner")
	}
	if d != cef.PagePermissionAccept {
		return "", nil
	}
	return b.openAppLinkCurrent(p, keep, settle != nil, "operator")
}

// withdrawAppLinkPrompts drops a tab's app-link prompts when the page that
// asked is gone: a new document committed, or the tab closed.
func (b *browserWiring) withdrawAppLinkPrompts(handle cef.Handle, cause string) {
	b.mu.Lock()
	var gone []pendingPagePrompt
	kept := b.pageAccess.prompts[:0]
	for _, p := range b.pageAccess.prompts {
		if p.appLink != "" && p.handle == handle {
			gone = append(gone, p)
			continue
		}
		kept = append(kept, p)
	}
	b.pageAccess.prompts = kept
	b.mu.Unlock()
	for _, p := range gone {
		b.log.Info("browser app link prompt withdrawn", "module", string(seam.ModuleBrowser), "receipt", true,
			"request_id", p.requestID, "tab_id", p.prompt.TabID, "origin", p.prompt.Origin, "app", p.prompt.App,
			"cause", cause, "waited_ms", time.Since(p.asked).Milliseconds())
	}
	if len(gone) > 0 && !b.browserWindowTearingDown() {
		b.postState()
	}
}
