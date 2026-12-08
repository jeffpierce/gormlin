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

// DocumentIdentity is the browser's committed main-frame URL and identity.
type DocumentIdentity struct {
	URL      string
	Document string
}

// DocumentReader names the committed document for the same browser as Capture.
type DocumentReader func(ctx context.Context) (DocumentIdentity, error)

// fileTabRead is an action that returns what the bound tab's page shows:
// its text, its accessibility tree, its colours, or what a
// script reads from it. Screenshot checks its native capture target separately.
func fileTabRead(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "evaluate":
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
	path, isFile, parseErr := tools.FileURLPath(url)
	if !isFile {
		return nil
	}
	if parseErr != nil {
		verdict := tools.ReadVerdict{PathClass: tools.ReadPathUnresolvable, Rule: tools.ReadRuleBoundary,
			Cause: parseErr.Error(), Reason: "project mode reads only local file URLs that can be resolved to a path"}
		slog.InfoContext(ctx, "browser page read refused by the project read boundary", append([]any{"module", FamilyModule,
			"action", action, "document_source", source, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
			"decision", "refused", "receipt", true}, verdict.Attrs()...)...)
		return newError(CodeDenied, action, "browser "+action+" is refused: "+verdict.RefusalReason(), parseErr)
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return nil
	}
	slog.InfoContext(ctx, "browser page read refused by the project read boundary", append([]any{"module", FamilyModule,
		"action", action, "document_source", source, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
		"decision", "refused", "receipt", true}, verdict.Attrs()...)...)
	return newError(CodeDenied, action, "browser "+action+" is refused: this tab shows a local file, and "+verdict.RefusalReason(), nil)
}

// capturedDocument names the document a Project-mode screenshot is about to
// capture, before the capture, and refuses a local file outside the boundary
// without capturing it. With no boundary there is nothing to tie and nothing
// is read: ok is false.
func (f *Family) capturedDocument(ctx context.Context, action string) (DocumentIdentity, bool, error) {
	if tools.ReadBoundaryFrom(ctx) == nil {
		return DocumentIdentity{}, false, nil
	}
	if f.Document == nil {
		return DocumentIdentity{}, true, f.refuseUnnamedDocument(ctx, action, "this browser cannot name the document it captures", nil)
	}
	before, err := f.Document(ctx)
	if err != nil || before.Document == "" || before.URL == "" {
		return DocumentIdentity{}, true, f.refuseUnnamedDocument(ctx, action, "the document being captured could not be named", err)
	}
	return before, true, f.refuseFileDocument(ctx, action, "captured_document", before.URL)
}

// confirmCapturedDocument rejects an image when Chromium's main-frame
// identity or its committed URL moved during the capture.
func (f *Family) confirmCapturedDocument(ctx context.Context, action string, before DocumentIdentity) error {
	after, err := f.Document(ctx)
	if err != nil {
		return f.refuseUnnamedDocument(ctx, action, "the document captured could not be named again after the capture", err)
	}
	if after != before {
		return f.refuseCaptureDocument(ctx, action, "changed_document", "the page changed to another document while it was being captured", nil)
	}
	return nil
}

func (f *Family) refuseUnnamedDocument(ctx context.Context, action, reason string, cause error) error {
	return f.refuseCaptureDocument(ctx, action, "unknown_document", reason, cause)
}

func (f *Family) refuseCaptureDocument(ctx context.Context, action, class, cause string, err error) error {
	verdict := tools.ReadVerdict{PathClass: class, Rule: tools.ReadRuleBoundary, Cause: cause, Reason: cause}
	slog.InfoContext(ctx, "browser page read refused by the project read boundary",
		append([]any{"module", FamilyModule, "action", action, "receipt", true, "decision", "refused",
			"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID)}, verdict.Attrs()...)...)
	return newError(CodeDenied, action, "browser "+action+" is refused in Project mode: "+verdict.RefusalReason(), err)
}
