package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// newTabURL is the one rule for a tab opened with no address of its own (the +
// button, Ctrl+T, the menu, an agent's new_tab without a URL): it opens the
// configured homepage, the same one startup uses, never a blank page. An
// explicit address is kept. The operator surfaces send about:blank as their
// "no address" placeholder, so those callers pass blankIsEmpty.
func (b *browserWiring) newTabURL(requested, path string, blankIsEmpty bool) string {
	if requested != "" && !(blankIsEmpty && requested == "about:blank") {
		return requested
	}
	chosen, basis := b.configuredHomepage(), "configured_homepage"
	if chosen == "" {
		chosen, basis = localBrowserHomeURL, "local_home"
	}
	b.log.Info("browser new tab url chosen", "module", string(seam.ModuleBrowser), "receipt", true,
		"path", path, "requested_url", shell.RedactNavigationURL(requested), "basis", basis, "navigation_url", shell.RedactNavigationURL(chosen))
	return chosen
}
