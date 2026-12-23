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
