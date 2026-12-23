package browser

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// pageOutsideGate is a local page this run's navigation gate did not open.
const pageOutsideGate = "page_loaded_outside_gate"

// refuseUngatedFile refuses what a page shows of a local file unless this
// run's own gate opened the file: only then are the bytes shown the file that
// was checked, and not whatever its path named when someone else loaded it.
// The tab is left as it is; the agent opens the page itself instead.
func (f *Family) refuseUngatedFile(ctx context.Context, action, source, url, run string) error {
	operation := string(tools.ExecutionContextFrom(ctx).OperationID)
	path, isFile, _ := tools.FileURLPath(url)
	if !isFile || run != "" && run == operation {
		return nil
	}
	cause := "the local file was loaded with no gate of an agent's run holding, so the bytes shown were not checked"
	if run != "" {
		cause = "the local file was opened by the gate of another run (" + run + ")"
	}
	logDocumentRefusal(ctx, action, source, tools.ReadVerdict{Path: path, PathClass: pageOutsideGate, Rule: tools.ReadRuleBoundary, Cause: cause})
	advice := "Open the page yourself in a new tab (new_tab with its address) and read it there"
	switch source {
	case "replaced_frame":
		advice = "The page was replaced a moment ago and the picture could still show it; take it again in a few seconds"
	case "snapshot":
		advice = "Open the page yourself in a new tab (new_tab with its address) and read it again without a cursor"
	}
	if tools.HasLocalReadRules(ctx) {
		return newError(CodeDenied, action, "This local page was not opened by this run, so its contents cannot be checked against folder rules. "+advice+".", nil)
	}
	return newError(CodeDenied, action, "browser "+action+" is refused in project mode: the local page \""+path+
		"\" was not opened by this run, so what it shows may not be the file that was checked ("+tools.ReadRuleBoundary+", "+pageOutsideGate+
		"). "+advice+". In an invisible one-page browser, use navigate instead of new_tab. The tab was left as it is.", nil)
}

// snapshotRun marks a stored page read with the run whose boundary it passed;
// "" when it was taken with none.
func snapshotRun(ctx context.Context) string {
	if tools.ReadBoundaryFrom(ctx) == nil && !tools.HasLocalReadRules(ctx) {
		return ""
	}
	return string(tools.ExecutionContextFrom(ctx).OperationID)
}

// refuseSnapshot holds a stored page read to the boundary that would hold the
// page itself.
func (f *Family) refuseSnapshot(ctx context.Context, action, url, run string) error {
	if tools.ReadBoundaryFrom(ctx) == nil && !tools.HasLocalReadRules(ctx) {
		return nil
	}
	if err := f.refuseFileDocument(ctx, action, "snapshot", url); err != nil {
		return err
	}
	return f.refuseUngatedFile(ctx, action, "snapshot", url, run)
}
