package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/browser/answersave"
	"github.com/jeffpierce/gormlin/internal/message"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/sso"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolswebsearch "github.com/jeffpierce/gormlin/internal/tools/websearch"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// configureNormalBrowser runs once; retryable browser startup is a later stage.
// It returns the identity authority whose reach gate the secure tabs use.
func (w *windowStartup) configureNormalBrowser(d windowDeps, browser *browserWiring, authority *message.Authority, palace *palacestore.Store) *sso.Authority {
	browser.configureOwnership(d.homes, palace, w.surface.Endpoint, authority.Cancel)
	browser.webmcpConfig = webmcp.Config{Settings: d.homes.Settings, Palace: palace,
		RedactURL: shell.RedactNavigationURL, Log: w.log}
	browser.SetFocusAddress(w.sh.FocusAddress)
	// One browser library per process: the browser session, the Palace save
	// and conversation's answer forward all read the same in-process memory.
	w.store.SetBrowserLibrary(browser.libraryStore)
	browser.answerPalace = answersave.New(d.homes, browser.libraryStore, palace, w.log)
	browser.answerPrime = w.store.BrowserAnswerPrime
	browser.answerValidator = func(ctx context.Context, endpoint seam.SurfaceEndpoint, ref seam.BrowserAnswerReference) error {
		return validateBrowserAnswerReference(ctx, w.store, endpoint, ref)
	}
	browser.configRevision = func() seam.ConfigRevision { return seam.ConfigRevisionInt(int64(d.configAuthority.Current().Revision)) }
	browser.privateAgentsDefault = func() (bool, seam.ConfigRevision) {
		snapshot := d.configAuthority.Current()
		return snapshot.Config.AgentsCanReadPrivateTabs(), seam.ConfigRevisionInt(int64(snapshot.Revision))
	}
	browser.configurePrivatePopupPolicy(d.configAuthority)
	browser.homepage = func() (string, seam.ConfigRevision) {
		snapshot := d.configAuthority.Current()
		return snapshot.Config.BrowserHomepage, seam.ConfigRevisionInt(int64(snapshot.Revision))
	}
	browser.searchPrefix = func() string { return d.configAuthority.Current().Config.BrowserSearchURLPrefix }
	browser.webSearch = func(load toolswebsearch.PageLoader) tools.RichHandler {
		return webSearchHandler(d.configAuthority, w.log, load)
	}
	browser.installDownloadTarget(d.configAuthority)
	browser.egress = newEgressGuard(d.configAuthority, w.log)
	browser.configureSiteRules(d.configAuthority)
	browser.agentTools = agentRoleTools(d.configAuthority)
	browser.pageAccess.config = d.configAuthority
	browser.pageAccess.current = d.configAuthority.PagePermissionSnapshot
	browser.pageAccess.subscribe = d.configAuthority.SubscribeConsumer
	browser.toolbarOrigin = tools.Origin{Kind: "local-gui-browser-controls", ID: string(w.surface.Endpoint.EndpointID)}
	identity := w.composeSSO(d, browser)
	// Outbound posts are safe before normal ingress is published.
	browser.SetRouter(w.gate.OutboundRouter())
	// Publish only the typed close-safe route once its adapter/ownership/service
	// pointers are initialized, before fanout or restored pages can raise dialogs.
	// Installing here would race those writes; holding startup's mutex while
	// handling a dialog would instead deadlock the native startup waiter.
	browser.startupState.mu.Lock()
	browser.startupState.installCloseSafe = func() { w.gate.InstallCloseSafeBrowser(browser.BrowserControl) }
	browser.startupState.mu.Unlock()
	return identity
}
