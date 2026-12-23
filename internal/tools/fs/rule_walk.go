package fs

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type walkFunc = func(path string, entry fs.DirEntry, err error, item walkItem) error

// testHookJudged runs once an entry is judged, before the walk opens it, looks
// at it or reads it; tests swap it there.
var testHookJudged func(path string)

func walkJudged(path string) {
	if testHookJudged != nil {
		testHookJudged(path)
	}
}

// ruled is a walk with no read boundary that path rules can decide.
func (w *boundedWalk) ruled() bool { return w.boundary == nil && w.rules != nil }

// shows reports whether the operator's rules let the walk show an entry of a
// folder it shows. A link is judged by where it leads. info is nil for a plain
// file the walk knows by its name only (DirHandle.Judge).
func (w *boundedWalk) shows(info fs.FileInfo, verdict tools.ReadVerdict) bool {
	switch {
	case w.rules == nil:
		return true
	case verdict.Dangling():
		// Only the link's own name can be reported as unreadable. Look and
		// Open retain the missing-target error and never follow it again.
		return w.rules.ShowsPlain(verdict.Path, info)
	case info != nil && tools.LeadsElsewhere(info):
		return w.rules.ShowsLink(verdict.Path, verdict.Target())
	}
	return w.rules.ShowsPlain(verdict.Path, info)
}

// walkRuled starts the walk with no read boundary when path rules can decide
// it. It goes on in walkDir, through the folders it holds open.
func (w *boundedWalk) walkRuled(ctx context.Context, action string, fn walkFunc) error {
	item := walkItem{walk: w, ctx: ctx, action: action, path: w.root, admitted: true}
	info, err := os.Lstat(w.root)
	if err != nil {
		return fn(w.root, nil, err, item)
	}
	entry := fs.FileInfoToDirEntry(info)
	if !entry.IsDir() {
		return fn(w.root, entry, nil, item)
	}
	dir, ok, err := w.rules.OpenRoot()
	if err != nil {
		return w.unopened(w.root, entry, err, item, fn)
	}
	if !ok {
		w.leaveReplaced(ctx, action, w.root)
		item.admitted = false
		return fn(w.root, entry, nil, item)
	}
	return w.walkDir(ctx, action, w.root, entry, dir, fn)
}

// unopened hands fn a folder that cannot be opened as filepath.WalkDir does:
// first the folder, which fn may ignore, then the error.
func (w *boundedWalk) unopened(path string, entry fs.DirEntry, err error, item walkItem, fn walkFunc) error {
	if w.ruled() {
		if err := fn(path, entry, nil, item); err != nil {
			return err
		}
	}
	return fn(path, entry, err, walkItem{walk: w, ctx: item.ctx, action: item.action, path: path})
}

// leaveReplaced counts an entry that is not the one the rules decided about.
func (w *boundedWalk) leaveReplaced(ctx context.Context, action, path string) {
	w.replaced++
	slog.InfoContext(ctx, "fs walk entry left out: it was replaced after the permission rules decided about it", "module", fsModule, "action", action,
		"operation_id", string(tools.ExecutionContextFrom(ctx).OperationID), "decision", "refused", "receipt", true,
		"read_path_class", tools.ReadPathReplaced, "path", path, "effect", "requested content withheld")
}

// look is Info for an entry of a ruled walk.
func (it walkItem) look() (fs.FileInfo, error) {
	var info fs.FileInfo
	ok, err := true, error(nil)
	if it.dir == nil {
		info, ok, err = it.walk.rules.LookRoot(it.path)
	} else if it, ok, err = it.identified(); ok && err == nil {
		walkJudged(it.path)
		info, ok, err = it.dir.Look(filepath.Base(it.path), it.info, it.verdict)
	}
	if !ok {
		it.walk.leaveReplaced(it.ctx, it.action, it.path)
		return nil, errEntryDenied
	}
	return info, err
}

// openRuled is Open for an entry of a ruled walk.
func (it walkItem) openRuled() (*os.File, bool, error) {
	var file *os.File
	ok, err := true, error(nil)
	if it.dir == nil {
		file, ok, err = it.walk.rules.OpenRootFile(it.path)
	} else if it, ok, err = it.identified(); ok && err == nil {
		walkJudged(it.path)
		file, _, err = it.dir.OpenFile(filepath.Base(it.path), it.path, it.verdict)
		ok = file != nil || err != nil
	}
	if !ok {
		it.walk.leaveReplaced(it.ctx, it.action, it.path)
	}
	return file, ok, err
}

// identified looks at a plain file the walk only knows by its listing, so that
// what is read is one file and no link.
func (it walkItem) identified() (walkItem, bool, error) {
	if it.info != nil {
		return it, true, nil
	}
	info, verdict, err := it.dir.CheckChild(filepath.Base(it.path), it.path)
	if err != nil {
		return it, true, err
	}
	it.info, it.verdict = info, verdict
	return it, !info.IsDir() && !tools.LeadsElsewhere(info), nil
}

// walkBelow goes to what a more exact rule allows inside a folder that is left
// out. The folders on the way are not listed; fn sees them so that an ignored
// one still hides what is in it.
func (w *boundedWalk) walkBelow(ctx context.Context, action, path string, entry fs.DirEntry, dir *tools.DirHandle, below []tools.Below, fn walkFunc) error {
	defer dir.Close()
	defer w.hold(path, dir)()
	for _, place := range below {
		err := fn(path, entry, nil, walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true, verdict: dir.Verdict()})
		if err == filepath.SkipDir {
			return nil
		}
		if err != nil {
			return err
		}
		name, rest, deeper := strings.Cut(place.Rel, string(filepath.Separator))
		childPath := filepath.Join(path, name)
		info, verdict, err := dir.CheckChild(name, childPath)
		if err != nil {
			continue // gone since the rule was looked at
		}
		child := fs.FileInfoToDirEntry(info)
		if !deeper {
			if !place.Is(info) {
				w.leaveReplaced(ctx, action, childPath)
				err = fn(childPath, child, nil, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
			} else {
				err = w.visit(ctx, action, childPath, child, dir, info, verdict, fn)
			}
			if err != nil && err != filepath.SkipDir {
				return err
			}
			continue
		}
		if !verdict.Allowed || !info.IsDir() || tools.LeadsElsewhere(info) {
			continue
		}
		walkJudged(childPath)
		sub, opened, err := dir.OpenSubdir(name, childPath, verdict)
		if err != nil {
			err = fn(childPath, child, err, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
		} else if sub == nil {
			w.deny(ctx, action, childPath, opened)
			err = fn(childPath, child, nil, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
		} else {
			place.Rel = rest
			err = w.walkBelow(ctx, action, childPath, child, sub, []tools.Below{place}, fn)
		}
		if err != nil && err != filepath.SkipDir {
			return err
		}
	}
	return nil
}

func (w *boundedWalk) notice() string {
	var parts []string
	if w.refused > 0 {
		parts = append(parts, tools.LeftOutNotice(w.refused)+" (counted as denied).")
	}
	if notice := w.rules.Notice(); notice != "" {
		parts = append(parts, notice+" (counted as denied).")
	}
	if w.replaced > 0 {
		parts = append(parts, "While this ran, something else was put in the place of an entry the permission rules had decided about; "+
			"it was left out (counted as denied). Try again for a full answer.")
	}
	return strings.Join(parts, " ")
}
