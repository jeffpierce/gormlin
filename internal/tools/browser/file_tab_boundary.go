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

// DocumentIdentity is one committed document as the page itself reports it:
// its URL, and an identity the browser gives that document alone (its main
// frame's script context). A new document that replaces the page has a new
// identity at once, even before the URL the host keeps for the tab catches up.
type DocumentIdentity struct {
	URL      string
	Document string
}

// DocumentReader reads the identity of the document the bound browser shows,
// from the page, not from the host's record of the tab.
type DocumentReader func(ctx context.Context) (DocumentIdentity, error)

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
	if err != nil {
		return DocumentIdentity{}, true, f.refuseUnnamedDocument(ctx, action, "the document being captured could not be named", err)
	}
	return before, true, f.refuseFileDocument(ctx, action, "captured_document", before.URL)
}

// confirmCapturedDocument ties a captured picture to its document: the page
// names its document again after the capture, and the picture is kept only
// when it is the same document named before. Pixels come from whatever
// document was showing during the capture, so a document that replaced the
// page in between, whatever URL the host has for the tab, is refused.
func (f *Family) confirmCapturedDocument(ctx context.Context, action string, before DocumentIdentity) error {
	after, err := f.Document(ctx)
	if err != nil {
		return f.refuseUnnamedDocument(ctx, action, "the document captured could not be named again after the capture", err)
	}
	if after != before {
		slog.InfoContext(ctx, "browser page read refused by the project read boundary", "module", FamilyModule,
			"action", action, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
			"decision", "refused", "receipt", true, "path_class", "changed_document", "rule", "project read boundary",
			"cause", "the page's document identity changed between the reads around the capture",
			"document_before", before.Document, "document_after", after.Document, "url_changed", after.URL != before.URL)
		return newError(CodeDenied, action, "browser "+action+" is refused in Project mode: the page changed to another document "+
			"while it was being captured, so the picture cannot be shown to be of a page inside the project folder and added folders", nil)
	}
	return nil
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
