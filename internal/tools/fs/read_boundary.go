package fs

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// boundedReadPath checks a folder an fs read handler is about to walk against
// the call's Project-tier read boundary and returns its resolved path. With no
// boundary (any other tier) path is returned unchanged. The tier gate already
// checked the call's argument; this catches what only the handler sees, such
// as a list pattern's own folder.
func boundedReadPath(ctx context.Context, action, path string) (string, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return path, nil
	}
	verdict := boundary.Check(path)
	if verdict.Allowed {
		return verdict.Path, nil
	}
	return "", readRefused(ctx, action, verdict)
}

// OpenRead opens path for an fs read. At the Project tier the boundary opens
// it and confirms the open handle is where the check looked, so a link changed
// after the check cannot lead the read out. A refusal is a CodeDenied tool
// error in plain words; an open failure is returned as is.
func OpenRead(ctx context.Context, action, path string) (*os.File, error) {
	boundary := tools.ReadBoundaryFrom(ctx)
	if boundary == nil {
		return os.Open(path)
	}
	file, verdict, err := boundary.Open(path)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, readRefused(ctx, action, verdict)
	}
	return file, nil
}

func readRefused(ctx context.Context, action string, verdict tools.ReadVerdict) error {
	slog.InfoContext(ctx, "fs read refused by the project read boundary", append([]any{"module", fsModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true}, verdict.Attrs()...)...)
	return newToolError(CodeDenied, "fs "+action+" is refused: "+verdict.Reason, nil)
}

// boundedWalk checks every entry a list or search walk meets against the
// read boundary before the walk descends into it, reads its metadata or opens
// it. A nil boundary (any tier but Project) admits everything.
type boundedWalk struct {
	boundary *tools.ReadBoundary
	root     string
	dirs     map[string]tools.ReadVerdict
	refused  int
	first    tools.ReadVerdict
}

func newBoundedWalk(ctx context.Context, root string) *boundedWalk {
	return &boundedWalk{boundary: tools.ReadBoundaryFrom(ctx), root: root, dirs: map[string]tools.ReadVerdict{}}
}

// admit decides one entry. A refused entry is counted, logged at Debug with
// its cause, and recorded by the caller as denied; the walk reports the count
// once at Info and in plain words.
func (w *boundedWalk) admit(ctx context.Context, action, path string, entry fs.DirEntry) (tools.ReadVerdict, bool) {
	if w.boundary == nil {
		return tools.ReadVerdict{Allowed: true, Path: path}, true
	}
	var verdict tools.ReadVerdict
	if parent, ok := w.dirs[parentDir(path)]; ok && path != w.root {
		verdict = w.boundary.CheckEntry(parent, path, entry)
	} else {
		verdict = w.boundary.Check(path)
	}
	if entry != nil && entry.IsDir() || path == w.root {
		w.dirs[path] = verdict
	}
	if verdict.Allowed {
		return verdict, true
	}
	if w.refused == 0 {
		w.first = verdict
	}
	w.refused++
	slog.DebugContext(ctx, "fs."+action+" skipped an entry outside the read boundary", append([]any{"module", fsModule, "path", path}, verdict.Attrs()...)...)
	return verdict, false
}

// open opens an admitted entry and confirms the handle, as OpenRead does. A
// refusal at open counts like a refusal at admit.
func (w *boundedWalk) open(ctx context.Context, action, path string, verdict tools.ReadVerdict) (*os.File, bool, error) {
	if w.boundary == nil {
		file, err := os.Open(path)
		return file, true, err
	}
	file, opened, err := w.boundary.OpenVerdict(verdict, path)
	if err != nil {
		return nil, true, err
	}
	if file == nil {
		if w.refused == 0 {
			w.first = opened
		}
		w.refused++
		slog.DebugContext(ctx, "fs."+action+" skipped a file that changed outside the read boundary", append([]any{"module", fsModule, "path", path}, opened.Attrs()...)...)
		return nil, false, nil
	}
	return file, true, nil
}

// ignoreOpener opens a .gitignore the walk's rules come from. At the Project
// tier a .gitignore that leads outside the boundary is not read; the walk
// then has no rules from it, and the refusal is logged with its cause.
func (w *boundedWalk) ignoreOpener(ctx context.Context, action string) func(string) (*os.File, error) {
	if w.boundary == nil {
		return os.Open
	}
	return func(path string) (*os.File, error) {
		file, verdict, err := w.boundary.Open(path)
		if err != nil {
			return nil, err
		}
		if file == nil {
			slog.DebugContext(ctx, "fs."+action+" did not read a .gitignore outside the read boundary", append([]any{"module", fsModule, "path", path}, verdict.Attrs()...)...)
			return nil, os.ErrPermission
		}
		return file, nil
	}
}

// report logs the walk's refusals once and returns the plain-words notice.
func (w *boundedWalk) report(ctx context.Context, action, directory string) string {
	if w.refused == 0 {
		return ""
	}
	slog.InfoContext(ctx, "fs."+action+" skipped entries outside the read boundary", append([]any{"module", fsModule,
		"directory", directory, "entries_skipped", w.refused}, w.first.Attrs()...)...)
	return boundaryNotice(w.refused)
}

func boundaryNotice(count int) string {
	subject := fmt.Sprintf("%d entries lead", count)
	if count == 1 {
		subject = "1 entry leads"
	}
	return subject + " outside the project folder and the folders the operator added, or into a credential location; project mode did not read them (counted as denied)."
}

func parentDir(path string) string { return filepath.Dir(path) }
