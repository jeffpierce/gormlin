package main

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/applink"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Re-read the same ordinary/session authority after lookup or choice work.
// This is a policy check only: the stock ingress still lacks exact initiating
// document ownership and the final native source/admission claim. Neither a
// current profile nor this check closes that separate native capability gap.
func (b *browserWiring) openAppLinkCurrent(p pendingPagePrompt, keep cef.ChromiumKeeps, claim bool, source string) (string, error) {
	err := cef.ErrPagePermissionRuleChanged
	if b.pagePermissionProfileCurrent(p.profile) {
		_, err = b.pagePermissionAdmission(p, cef.PagePermissionAccept, keep, claim)
	}
	if err != nil {
		b.log.Info("browser app link policy changed before handoff", "module", "browser", "receipt", true,
			"request_id", p.requestID, "tab_id", p.prompt.TabID, "scope", pagePermissionScope(p.profile),
			"source", source, "effect", "os_handoff_not_started")
		return "page_permission_changed", err
	}
	scheme, _ := applink.Scheme(p.appLink)
	if err := b.openAppLink(p.handle, scheme, p.prompt.App, p.prompt.Origin, p.appLink, source); err != nil {
		return "app_link_handoff_unconfirmed", fmt.Errorf("the operating system did not confirm the handoff to %s; it may already have opened", p.prompt.App)
	}
	return "", nil
}
