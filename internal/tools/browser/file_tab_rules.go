package browser

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func admitFileURL(ctx context.Context, action, url string) error {
	if !tools.HasLocalReadRules(ctx) {
		return nil
	}
	path, file, err := tools.FileURLPath(url)
	if !file {
		return nil
	}
	if err != nil {
		return newError(CodeDenied, action, "The local file address cannot be checked against folder rules.", nil)
	}
	return tools.AdmitLocalReads(ctx, path)
}

// ruledPage is what a run under folder rules may be told of a page without
// reading it. The address is held to the rules for the path it names; it never
// asks, so one protected tab does not hide the others. Page text is left out
// for any local page: nothing here tells which file it was loaded from, and
// read_page checks that. fromFile marks a title a local page reported before
// the tab moved on.
func ruledPage(ctx context.Context, url string, fromFile bool) (local, titled, named bool) {
	if !tools.HasLocalReadRules(ctx) {
		return false, true, true
	}
	path, local, err := tools.FileURLPath(url)
	return local, !local && !fromFile, !local || err == nil && tools.CheckLocalRead(ctx, path) == nil
}

// viewTab is tab as the agent sees it in list_tabs.
func viewTab(ctx context.Context, tab TabInfo) TabInfo {
	local, titled, named := ruledPage(ctx, tab.URL, tab.TitleFromFile)
	if !titled {
		tab.Title = ""
	}
	if !named {
		tab.URL, tab.Withheld = "", protectedPageWithheld
	}
	// A popup window's dialog is listed with the tab that opened it; a local
	// page there has no origin.
	if tab.Dialog != nil && (local || tools.HasLocalReadRules(ctx) && tab.Dialog.Origin == "") {
		tab.Dialog = &DialogInfo{ID: tab.Dialog.ID, Kind: tab.Dialog.Kind}
	}
	return tab
}

// usesShownPage tells the actions that read or act on the page the tab shows
// from those that leave it, use another browser or name their own tab. A
// protected page must not hold the tab. For those that go to another page the
// navigation gate decides the page they go to. reload opens the same file again.
func usesShownPage(action string) bool {
	switch action {
	case "navigate", "back", "forward", "home", "stop", "close_tab", "new_tab", "list_tabs", "fetch_page", "webmcp_sites",
		"screenshot": // checks the page around its own capture
		return false
	}
	return true
}

// Switch and dialog actions with an explicit tab id don't have an
// active-document binding. Check the requested tab, never the active one.
func (f *Family) admitNamedTab(ctx context.Context, action, id string) error {
	if f.ListTabs == nil {
		return newError(CodeDenied, action, "Cannot check the target tab against folder rules.", nil)
	}
	for _, tab := range f.ListTabs().Tabs {
		if tab.ID == id {
			return admitFileURL(ctx, action, tab.URL)
		}
	}
	return newError(CodeDenied, action, "The target tab is no longer available.", nil)
}
