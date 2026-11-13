package main

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/browser/answersave"
	"github.com/jeffpierce/gormlin/internal/message"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/sso"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// startNormalBrowser keeps the browser setup at its original composition point.
// It returns the identity authority whose reach gate the secure tabs use.
func (w *windowStartup) startNormalBrowser(d windowDeps, browser *browserWiring, authority *message.Authority, palace *palacestore.Store) *sso.Authority {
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
	browser.homepage = func() (string, seam.ConfigRevision) {
		snapshot := d.configAuthority.Current()
		return snapshot.Config.BrowserHomepage, seam.ConfigRevisionInt(int64(snapshot.Revision))
	}
	browser.searchPrefix = func() string { return d.configAuthority.Current().Config.BrowserSearchURLPrefix }
	browser.egress = newEgressGuard(d.configAuthority, w.log)
	browser.agentTools = agentRoleTools(d.configAuthority)
	browser.pageAccess.config = d.configAuthority
	browser.pageAccess.current = func() ([]seam.PagePermissionRule, uint64) {
		snapshot := d.configAuthority.Current()
		return snapshot.Config.PagePermissions, snapshot.Revision
	}
	browser.pageAccess.subscribe = d.configAuthority.SubscribeConsumer
	browser.toolbarOrigin = tools.Origin{Kind: "local-gui-browser-controls", ID: string(w.surface.Endpoint.EndpointID)}
	identity := w.composeSSO(d, browser)
	// Outbound posts are safe before normal ingress is published.
	browser.SetRouter(w.gate.OutboundRouter())
	if wireErr := browser.Start(w.ctx, w.registry, d.cfg.DataRoot, string(d.standing.ConversationID), d.cfg.BrowserHomepage); wireErr != nil {
		w.log.Error("window browser wiring failed", "effect", "browser_unavailable", "module", "cli", "receipt", true,
			"stage", "browser-wiring", "error_type", fmt.Sprintf("%T", wireErr), "error", wireErr.Error())
	}
	// From here a link the OS hands this process (default browser) can open as a tab.
	d.activation.BindBrowser(browser.openExternalURL)
	return identity
}
