package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// hold has the walk read the ignore rules of an open folder through it, until
// the returned func is called.
func (w *boundedWalk) hold(path string, dir *tools.DirHandle) func() {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute // as ignoreState names it
	}
	w.dirs[path] = dir
	return func() { delete(w.dirs, path) }
}

// ignoreOpener opens a .gitignore the walk's rules come from. At the Project
// tier a .gitignore that leads outside the boundary is not read, and at every
// tier one the operator's rules close is not; the walk then has no rules from
// it, and the refusal is logged with its cause.
func (w *boundedWalk) ignoreOpener(ctx context.Context, action string, omissions *Omissions) func(string) (*os.File, error) {
	return func(path string) (*os.File, error) {
		if w.ruled() {
			return w.openIgnore(ctx, action, path, omissions)
		}
		if w.boundary == nil {
			return os.Open(path)
		}
		var file *os.File
		var verdict tools.ReadVerdict
		var err error
		if dir, ok := w.dirs[filepath.Dir(path)]; ok {
			// The folder is open and proven: read its .gitignore through it.
			file, verdict, err = dir.OpenEntry(filepath.Base(path), path)
		} else {
			file, verdict, err = w.boundary.Open(path)
		}
		if err != nil {
			return nil, err
		}
		if file == nil {
			return nil, readRefused(ctx, action, verdict)
		}
		if w.rules != nil { // the rules decide about the file that was opened
			info, err := file.Stat()
			if err != nil || !w.rules.ShowsLink(verdict.Path, info) {
				_ = file.Close()
				return nil, errors.Join(errEntryDenied, err) // decide logged the rule
			}
		}
		return file, nil
	}
}

// openIgnore opens the .gitignore the rules decide about, through its open
// folder. One beside a root that is a file has none.
func (w *boundedWalk) openIgnore(ctx context.Context, action, path string, omissions *Omissions) (*os.File, error) {
	dir, held := w.dirs[filepath.Dir(path)]
	if !held {
		file, ok, err := w.rules.OpenShown(path)
		if err == nil && !ok {
			err = errEntryDenied
		}
		return file, err
	}
	name := filepath.Base(path)
	_, verdict, err := dir.CheckChild(name, path)
	if err != nil {
		return nil, err
	}
	if !w.rules.ShowsLink(verdict.Path, verdict.Target()) {
		return nil, errEntryDenied
	}
	walkJudged(path)
	file, _, err := dir.OpenFile(name, path, verdict)
	if err != nil {
		return nil, err
	}
	if file == nil {
		w.leaveReplaced(ctx, action, path)
		omissions.Skipped("denied", path)
		return nil, errEntryDenied
	}
	return file, nil
}
