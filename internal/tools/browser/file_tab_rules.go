package browser

import (
	"context"
	"time"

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

// mayRead reports whether folder rules let the agent read the page at url. It
// never asks, so one protected tab does not hide the others.
func mayRead(ctx context.Context, url string) bool {
	path, local, err := tools.FileURLPath(url)
	return !local || !tools.HasLocalReadRules(ctx) || err == nil && tools.CheckLocalRead(ctx, path) == nil
}

// CheckShownPage refuses a page the agent may not read, as read_page does: for
// the tools a page offers.
func (f *Family) CheckShownPage(ctx context.Context, action string) error {
	_, _, err := f.shownDocument(ctx, action, time.Time{})
	return err
}
