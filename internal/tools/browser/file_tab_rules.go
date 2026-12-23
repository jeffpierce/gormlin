package browser

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// shownFile is the local file the rules decide about for a page at url. loaded
// is the file its document came from, links followed ("" when not known). It
// counts when the address leads somewhere else by now: the page still shows
// what was loaded.
func shownFile(url, loaded string) (path string, file bool, err error) {
	path, file, err = tools.FileURLPath(url)
	if loaded == "" || file && err == nil && tools.LocalFilePlace(path) == loaded {
		return path, file, err
	}
	return loaded, true, nil
}

func admitFileURL(ctx context.Context, action, url, loaded string) error {
	if !tools.HasLocalReadRules(ctx) {
		return nil
	}
	path, file, err := shownFile(url, loaded)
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
func fileURLReadable(ctx context.Context, url, loaded string) bool {
	if !tools.HasLocalReadRules(ctx) {
		return true
	}
	path, file, err := shownFile(url, loaded)
	return !file || err == nil && tools.CheckLocalRead(ctx, path) == nil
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
			return admitFileURL(ctx, action, tab.URL, tab.File)
		}
	}
	return newError(CodeDenied, action, "The target tab is no longer available.", nil)
}
