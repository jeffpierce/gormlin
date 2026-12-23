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

// fileURLReadable never asks: one protected tab must not stop the agent from
// seeing the others.
func fileURLReadable(ctx context.Context, url string) bool {
	if !tools.HasLocalReadRules(ctx) {
		return true
	}
	path, file, err := tools.FileURLPath(url)
	return !file || err == nil && tools.CheckLocalRead(ctx, path) == nil
}

// usesShownPage tells the actions that read or act on the page the tab shows
// from those that leave it, use another browser or name their own tab. A
// protected page must not hold the tab.
func usesShownPage(action string) bool {
	switch action {
	case "navigate", "home", "stop", "new_tab", "list_tabs", "fetch_page", "webmcp_sites",
		"screenshot": // checks the page around its own capture
		return false
	}
	return true
}

// Switch, close and dialog actions with an explicit tab id don't have an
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
