package browser

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// DocumentIdentity is what the browser an action is bound to shows, as the
// browser process names it: never what page script says, and never the active
// tab looked up separately.
type DocumentIdentity struct {
	URL      string // the committed main-frame URL
	Document string // changes with every main-frame navigation
	// Files are the local files its frames show; Replaced, those a frame
	// stopped showing recently, which a picture can still hold.
	Files []string
	// FileRun is the operation whose navigation gate opened every local file
	// on the page; "" when any was loaded outside a gate, such as a page the
	// person opened, so the bytes shown were never checked.
	FileRun    string
	Replaced   []ReplacedFile
	ObservedAt time.Time
}

// ReplacedFile is a local file a frame showed until At; Run is its FileRun.
type ReplacedFile struct {
	URL string
	Run string
	At  time.Time
}

// DocumentReader names the document the bound browser shows now, the same
// browser the action reads or captures.
type DocumentReader func(ctx context.Context) (DocumentIdentity, error)

// GuardFileNavigation has gate decide every local file the bound browser's
// page is about to open, or (resource) load as an image, style or script,
// while this action's run drives it. An allowed file comes back open, and the
// page must be given that file's bytes, never the path again; a missing one is
// an error that is fs.ErrNotExist. No file and no error: not held to the gate.
// nil removes it.
type GuardFileNavigation func(ctx context.Context, gate func(url string, resource bool) (*localfile.Opened, error))

// replacedPixels is how long a picture can still show a page after another
// replaced it. Chromium keeps the old page on screen until the new one draws
// and drops it after 4 seconds at the latest; one more is for the display.
const replacedPixels = 5 * time.Second

// fileTabRead is an action that returns what the bound tab's page shows:
// its text, its accessibility tree, its colours, or what a
// script reads from it. Screenshot also ties its picture to the document.
func fileTabRead(action string) bool {
	switch action {
	case "read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "evaluate":
		return true
	}
	return false
}

// shownDocument names the bound document under a read policy and refuses it
// when it, or a frame in it, is a local file outside the read boundary. The
// navigation gate stops the files an agent's page opens; this covers a file
// that got there another way, such as the operator's own navigation. One in
// the project is refused too when this run's gate did not open it: its path
// passes the check, but the bytes on screen were never checked. A file
// replaced after a nonzero since is held to the same. bound is false with no boundary: then
// nothing is read. A document that cannot be named is refused, because
// nothing then proves what a read would show.
func (f *Family) shownDocument(ctx context.Context, action string, since time.Time) (shown DocumentIdentity, bound bool, err error) {
	if tools.ReadBoundaryFrom(ctx) == nil && !tools.HasLocalReadRules(ctx) {
		return DocumentIdentity{}, false, nil
	}
	if f.Document == nil {
		return DocumentIdentity{}, true, f.refuseDocument(ctx, action, "unknown_document", "this browser cannot name the document it shows", nil)
	}
	shown, err = f.Document(ctx)
	if err != nil || shown.Document == "" || shown.URL == "" {
		return DocumentIdentity{}, true, f.refuseDocument(ctx, action, "unknown_document", "the browser could not name the document this tab shows", err)
	}
	if err := f.checkShownFrames(ctx, action, shown); err != nil {
		return DocumentIdentity{}, true, err
	}
	if since.IsZero() {
		return shown, true, nil
	} // First look: nothing from before it can enter a DOM read.
	for _, file := range shown.Replaced {
		if !file.At.After(since) {
			continue
		}
		if err := f.refuseFileDocument(ctx, action, "replaced_frame", file.URL); err != nil {
			return DocumentIdentity{}, true, err
		}
		if err := f.refuseUngatedFile(ctx, action, "replaced_frame", file.URL, file.Run); err != nil {
			return DocumentIdentity{}, true, err
		}
	}
	return shown, true, nil
}

// refuseFileDocument checks one document URL, one the browser process names
// or the one a page read reports it walked, against the read boundary.
func (f *Family) refuseFileDocument(ctx context.Context, action, source, url string) error {
	file, err := f.openFileDocument(ctx, action, source, url)
	if file != nil {
		_ = file.Close()
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the browser shows its own not-found page
	}
	return err
}

// openFileDocument is refuseFileDocument that keeps an allowed file open, so
// what was checked is what is read. A missing file is its open error.
func (f *Family) openFileDocument(ctx context.Context, action, source, url string) (*os.File, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil && !tools.HasLocalReadRules(ctx) {
		return nil, nil
	}
	path, isFile, parseErr := tools.FileURLPath(url)
	if !isFile {
		return nil, nil
	}
	verdict := tools.ReadVerdict{PathClass: tools.ReadPathUnresolvable, Rule: tools.ReadRuleBoundary,
		Reason: "project mode reads only local file URLs that can be resolved to a path"}
	if parseErr != nil {
		verdict.Cause = parseErr.Error()
	} else {
		// Opened, not only resolved: a hard link to a credential file is told
		// by the file, not by its path.
		if tools.HasLocalReadRules(ctx) {
			var err error
			if source == "navigation" || source == "page_resource" || source == "replaced_frame" || source == "walked_document" {
				err = tools.CheckLocalRead(ctx, path)
			} else {
				err = tools.AdmitLocalReads(ctx, path)
			}
			if err != nil {
				return nil, err
			}
		}
		var file *os.File
		var opened tools.ReadVerdict
		var err error
		if boundary == nil {
			file, err = os.Open(path)
		} else {
			file, opened, err = boundary.Open(path)
		}
		if file != nil {
			if err := tools.ConfirmLocalFile(ctx, path, file); err != nil {
				_ = file.Close()
				return nil, err
			}
		}
		if file != nil || errors.Is(err, fs.ErrNotExist) {
			return file, err
		}
		if verdict.Cause = opened.Cause; err == nil {
			verdict = opened
		} else {
			verdict.Cause = "the file could not be opened to check what it is: " + err.Error()
		}
	}
	if boundary == nil {
		verdict.Rule = tools.ReadRulePermission
		logDocumentRefusal(ctx, action, source, verdict)
		return nil, newError(CodeDenied, action, "The local file could not be checked against folder rules.", nil)
	}
	logDocumentRefusal(ctx, action, source, verdict)
	what := "this tab shows a local file, and "
	switch source {
	case "replaced_frame":
		what = "this tab showed a local file until a moment ago and the picture could still show it; take it again in a few seconds. In detail: "
	case "navigation":
		what = "the page tried to open a local file and was stopped, so the tab still shows the page it had: "
	}
	return nil, newError(CodeDenied, action, "browser "+action+" is refused: "+what+verdict.RefusalText("browser"), parseErr)
}

// confirmCapturedDocument rejects an image when Chromium's main-frame
// identity or its committed URL moved during the capture, or when the picture
// could hold a local file outside the boundary.
func (f *Family) confirmCapturedDocument(ctx context.Context, action string, before DocumentIdentity) error {
	after, _, err := f.shownDocument(ctx, action, before.ObservedAt.Add(-replacedPixels))
	if err != nil {
		return err
	}
	if after.Document != before.Document || after.URL != before.URL {
		return f.refuseDocument(ctx, action, "changed_document", "the page changed to another document while it was being captured", nil)
	}
	return nil
}

// refuseDocument is the refusal when no one document can be tied to the read.
func (f *Family) refuseDocument(ctx context.Context, action, class, cause string, err error) error {
	logDocumentRefusal(ctx, action, "browser_process", tools.ReadVerdict{PathClass: class, Rule: tools.ReadRuleBoundary, Cause: cause})
	if tools.HasLocalReadRules(ctx) {
		return newError(CodeDenied, action, "The browser cannot check this tab against folder rules: "+cause+". Wait for the page to finish loading and try again.", nil)
	}
	return newError(CodeDenied, action, "browser "+action+" is refused in project mode: "+cause+" ("+tools.ReadRuleBoundary+", "+class+
		"). Wait for the page to finish loading and try again, or ask the operator to change the tier.", err)
}

func logDocumentRefusal(ctx context.Context, action, source string, verdict tools.ReadVerdict) {
	message := "browser page read refused by the project read boundary"
	if tools.ReadBoundaryFrom(ctx) == nil {
		message = "browser page read refused under folder rules"
	}
	slog.InfoContext(ctx, message, append([]any{"module", FamilyModule,
		"action", action, "document_source", source, "operation_id", string(tools.ExecutionContextFrom(ctx).OperationID),
		"decision", "refused", "receipt", true}, verdict.Attrs()...)...)
}

// A decision can wait on a card. Check again immediately before reading,
// not against frames CEF first noticed were gone during this observation.
// A screenshot still has to account for old pixels (see confirmCapturedDocument).
func (f *Family) refreshReadDecision(ctx context.Context, action string, before DocumentIdentity) (DocumentIdentity, error) {
	after, err := f.Document(ctx)
	if err != nil || after.Document == "" || after.URL == "" {
		return DocumentIdentity{}, f.refuseDocument(ctx, action, "unknown_document", "the browser could not name the document this tab shows", err)
	}
	if sameReadPage(before, after) {
		return after, nil
	}
	slog.InfoContext(ctx, "browser read page changed before use", "module", FamilyModule, "receipt", true, "action", action, "operation_id", tools.ExecutionContextFrom(ctx).OperationID, "decision", "recheck")
	if err := f.checkShownFrames(ctx, action, after); err != nil {
		return DocumentIdentity{}, err
	}
	current, err := f.Document(ctx)
	if err != nil || !sameReadPage(after, current) {
		return DocumentIdentity{}, f.refuseDocument(ctx, action, "changed_document", "the page changed again while checking folder rules", err)
	}
	return current, nil
}

func sameReadPage(a, b DocumentIdentity) bool {
	return a.Document == b.Document && a.URL == b.URL && a.FileRun == b.FileRun && slices.Equal(a.Files, b.Files)
}

func (f *Family) checkShownFrames(ctx context.Context, action string, shown DocumentIdentity) error {
	for _, url := range append([]string{shown.URL}, shown.Files...) {
		if err := f.refuseFileDocument(ctx, action, "browser_process_frame", url); err != nil {
			return err
		}
		if err := f.refuseUngatedFile(ctx, action, "browser_process_frame", url, shown.FileRun); err != nil {
			return err
		}
	}
	return nil
}
