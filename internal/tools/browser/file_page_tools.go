package browser

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// GuardPageTools decides the shown page for a browser action that lives in
// another package (webmcp_list, webmcp_call) the way read_page is decided. It
// refuses or asks before the action starts. The returned check is for later in
// the same action: it decides the page again as it is by then, and also the
// local file at url, the address of the document the action really uses (""
// when that is only the shown page). With acts, the page may navigate because
// of the action, and is held to the same gate as after a click.
func (f *Family) GuardPageTools(ctx context.Context, action string, acts bool) (check func(url string) error, err error) {
	if err := f.takeStoppedFile(ctx, action); err != nil {
		return nil, err
	}
	before, bound, err := f.shownDocument(ctx, action, time.Now())
	if err != nil {
		return nil, err
	}
	if acts {
		f.guardFileNavigation(ctx, action)
	}
	return func(url string) error {
		if !bound {
			return nil
		}
		if err := f.takeStoppedFile(ctx, action); err != nil {
			return err
		}
		shown, _, err := f.shownDocument(ctx, action, before.ObservedAt)
		if err != nil || url == "" || url == shown.URL {
			return err
		}
		if err := f.refuseFileDocument(ctx, action, "page_tools", url); err != nil {
			return err
		}
		return f.refuseUngatedFile(ctx, action, "page_tools", url, shown.FileRun)
	}, nil
}

// RememberedPageReadable reports whether the agent may be told of a page seen
// earlier. origin is as the WebMCP index names it: for a local page "file://"
// and the decoded path. Like the tab list it never asks. A path that is not
// whole cannot be matched with a rule and is not readable: the index drops the
// server from a network share.
func RememberedPageReadable(ctx context.Context, origin string) bool {
	path, local := strings.CutPrefix(origin, "file://")
	if !local || !tools.HasLocalReadRules(ctx) {
		return true
	}
	page := (&url.URL{Scheme: "file", Path: path}).String()
	file, _, err := tools.FileURLPath(page)
	return err == nil && filepath.IsAbs(file) && tools.CheckLocalRead(ctx, file) == nil
}
