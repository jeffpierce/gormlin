package browser

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// fileTabRead is an action that returns what the active tab's page shows:
// its text, its accessibility tree, its colours, a picture of it, or what a
// script reads from it.
func fileTabRead(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "screenshot", "evaluate":
		return true
	}
	return false
}

// refuseFileTabOutside refuses, at the Project tier, a page read of an active
// tab whose committed URL is a local file outside the read boundary. The
// navigation gate checks the URL a tool opens; this covers a file page that
// got there another way, such as a link followed inside a file page, history,
// or the operator's own navigation.
func (f *Family) refuseFileTabOutside(ctx context.Context, action string) error {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil || f.ListTabs == nil {
		return nil
	}
	list := f.ListTabs()
	var current string
	for _, tab := range list.Tabs {
		if tab.ID == list.ActiveTabID {
			current = tab.URL
			break
		}
	}
	path, isFile := tools.FileURLPath(current)
	if !isFile {
		return nil
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return nil
	}
	slog.InfoContext(ctx, "browser page read refused by the project read boundary", append([]any{"module", FamilyModule,
		"action", action, "tab_id", list.ActiveTabID, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
		"decision", "refused", "receipt", true}, verdict.Attrs()...)...)
	return newError(CodeDenied, action, "browser "+action+" is refused: this tab shows a local file, and "+verdict.Reason, nil)
}
