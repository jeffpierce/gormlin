package browser

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// DocumentURL names the committed URL of the document that the browser this
// action is bound to shows now (BeginAction's binding on the visible browser,
// the run's own browser when headless). It is never the active tab looked up
// separately: the tab that is active can differ from the one being read.
type DocumentURL func(ctx context.Context) (string, error)

// fileTabRead is an action that returns what the bound tab's page shows:
// its text, its accessibility tree, its colours, a picture of it, or what a
// script reads from it.
func fileTabRead(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "screenshot", "evaluate":
		return true
	}
	return false
}

// refuseFileTabOutside refuses, at the Project tier, a page read of the bound
// document when its committed URL is a local file outside the read boundary.
// The navigation gate checks the URL a tool opens; this covers a file page that
// got there another way, such as a link followed inside a file page, history,
// or the operator's own navigation. With no way to name the bound document the
// read is refused, because nothing then proves what it would show.
func (f *Family) refuseFileTabOutside(ctx context.Context, action string) error {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return nil
	}
	if f.DocumentURL == nil {
		return f.refuseUnnamedDocument(ctx, action, "this browser cannot name the document it shows", nil)
	}
	current, err := f.DocumentURL(ctx)
	if err != nil {
		return f.refuseUnnamedDocument(ctx, action, "the document this read sees could not be named", err)
	}
	return f.refuseFileDocument(ctx, action, "bound_document", current)
}

// refuseFileDocument checks one document URL, the one the bound browser names
// or the one a page read reports it walked, against the read boundary.
func (f *Family) refuseFileDocument(ctx context.Context, action, source, url string) error {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return nil
	}
	path, isFile := tools.FileURLPath(url)
	if !isFile {
		return nil
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return nil
	}
	slog.InfoContext(ctx, "browser page read refused by the project read boundary", append([]any{"module", FamilyModule,
		"action", action, "document_source", source, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
		"decision", "refused", "receipt", true}, verdict.Attrs()...)...)
	return newError(CodeDenied, action, "browser "+action+" is refused: this tab shows a local file, and "+verdict.Reason, nil)
}

func (f *Family) refuseUnnamedDocument(ctx context.Context, action, reason string, cause error) error {
	attrs := []any{"module", FamilyModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true,
		"path_class", "unknown_document", "rule", "project read boundary", "reason", reason}
	if cause != nil {
		attrs = append(attrs, "cause", cause)
	}
	slog.InfoContext(ctx, "browser page read refused by the project read boundary", attrs...)
	return newError(CodeDenied, action, "browser "+action+" is refused in Project mode: "+reason+
		", so it cannot be shown to be inside the project folder and added folders", cause)
}
