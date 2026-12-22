package fs

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type walkFunc = func(path string, entry fs.DirEntry, err error, item walkItem) error

// shows reports whether the operator's rules let the walk show an entry of a
// folder it shows. real is where the entry leads, a link followed.
func (w *boundedWalk) shows(info fs.FileInfo, real string) bool {
	switch {
	case w.rules == nil:
		return true
	case tools.LeadsElsewhere(info):
		return w.rules.ShowsLink(real)
	case !info.IsDir() && !w.rules.JudgesFiles():
		return true
	}
	return w.rules.ShowsPlain(real, info)
}

// walkRuled is the walk with no read boundary when path rules can decide it:
// filepath.WalkDir from start, a path that is shown and leads to real, minus
// what the rules leave out.
func (w *boundedWalk) walkRuled(ctx context.Context, action, start, real string, fn walkFunc) error {
	return filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
		item := walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true}
		at := real
		if err == nil && path != start {
			var info fs.FileInfo
			if info, err = entry.Info(); os.IsNotExist(err) {
				return nil
			}
			if err == nil && !w.rules.JudgesFiles() && !info.IsDir() && !tools.LeadsElsewhere(info) {
				return w.tell(fn, path, entry, nil, item)
			}
			rel, relErr := filepath.Rel(start, path)
			if err == nil {
				err = relErr
			}
			at = filepath.Join(real, rel)
			if err == nil && !w.showsNamed(info, at, path) {
				w.rules.LeaveOut()
				item.admitted = false
				if err := w.tell(fn, path, entry, nil, item); err != nil && err != filepath.SkipDir || !entry.IsDir() {
					return err
				}
				if err := w.walkBelowNamed(ctx, action, path, at, entry, fn); err != nil {
					return err
				}
				return filepath.SkipDir
			}
		}
		return w.tell(fn, path, entry, err, item)
	})
}

func (w *boundedWalk) showsNamed(info fs.FileInfo, real, path string) bool {
	if tools.LeadsElsewhere(info) {
		return w.rules.ShowsPath(path)
	}
	return w.shows(info, real)
}

// tell remembers that fn ended the walk: a walk inside a walk ends both.
func (w *boundedWalk) tell(fn walkFunc, path string, entry fs.DirEntry, err error, item walkItem) error {
	result := fn(path, entry, err, item)
	w.done = w.done || result == filepath.SkipAll
	return result
}

// walkBelowNamed goes to what a more exact rule allows inside a folder that is
// left out. The folders on the way are not listed; fn sees them so that an
// ignored one still hides what is in it.
func (w *boundedWalk) walkBelowNamed(ctx context.Context, action, path, real string, entry fs.DirEntry, fn walkFunc) error {
	for _, below := range w.rules.ShownBelow(real) {
		at, folder, open := path, entry, true
		names := strings.Split(below, string(filepath.Separator))
		for i := 0; ; i++ {
			err := w.tell(fn, at, folder, nil, walkItem{walk: w, ctx: ctx, action: action, path: at, admitted: true})
			if err != nil && err != filepath.SkipDir {
				return err
			}
			if open = err == nil; !open || i == len(names)-1 {
				break
			}
			at = filepath.Join(at, names[i])
			info, err := os.Lstat(at)
			if err != nil {
				open = false // gone since the rule was looked at
				break
			}
			folder = fs.FileInfoToDirEntry(info)
		}
		if !open {
			continue
		}
		if err := w.walkRuled(ctx, action, filepath.Join(path, below), filepath.Join(real, below), fn); err != nil {
			return err
		}
		if w.done {
			return filepath.SkipAll
		}
	}
	return nil
}

// walkBelow is walkBelowNamed through the folder's open handle.
func (w *boundedWalk) walkBelow(ctx context.Context, action, path string, entry fs.DirEntry, dir *tools.DirHandle, below []string, fn walkFunc) error {
	defer dir.Close()
	w.dirs[path] = dir
	defer delete(w.dirs, path)
	for _, rel := range below {
		err := fn(path, entry, nil, walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true, verdict: dir.Verdict()})
		if err == filepath.SkipDir {
			return nil
		}
		if err != nil {
			return err
		}
		name, rest, deeper := strings.Cut(rel, string(filepath.Separator))
		info, err := dir.Lstat(name)
		if err != nil {
			continue // gone since the rule was looked at
		}
		child := fs.FileInfoToDirEntry(info)
		if !deeper {
			if err := w.walkChild(ctx, action, path, child, dir, fn); err != nil && err != filepath.SkipDir {
				return err
			}
			continue
		}
		childPath := filepath.Join(path, name)
		_, verdict, err := dir.CheckChild(name, childPath)
		if err != nil || !verdict.Allowed || !info.IsDir() || tools.LeadsElsewhere(info) {
			continue
		}
		sub, opened, err := dir.OpenSubdir(name, childPath, verdict)
		if err != nil {
			err = fn(childPath, child, err, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
		} else if sub == nil {
			w.deny(ctx, action, opened)
		} else {
			err = w.walkBelow(ctx, action, childPath, child, sub, []string{rest}, fn)
		}
		if err != nil && err != filepath.SkipDir {
			return err
		}
	}
	return nil
}

// ignoreOpener opens a .gitignore the walk's rules come from. At the Project
// tier a .gitignore that leads outside the boundary is not read, and at every
// tier one the operator's rules close is not; the walk then has no rules from
// it, and the refusal is logged with its cause.
func (w *boundedWalk) ignoreOpener(ctx context.Context, action string) func(string) (*os.File, error) {
	return func(path string) (*os.File, error) {
		var file *os.File
		var verdict tools.ReadVerdict
		var err error
		if w.boundary == nil {
			file, err = os.Open(path)
		} else if dir, ok := w.dirs[filepath.Dir(path)]; ok {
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
		if w.rules != nil && !(w.boundary == nil && w.rules.ShowsPath(path) || w.boundary != nil && w.rules.ShowsLink(verdict.Path)) {
			_ = file.Close()
			return nil, errEntryDenied // decide logged the rule
		}
		return file, nil
	}
}

func (w *boundedWalk) notice() string {
	var parts []string
	if w.refused > 0 {
		parts = append(parts, tools.LeftOutNotice(w.refused)+" (counted as denied).")
	}
	if notice := w.rules.Notice(); notice != "" {
		parts = append(parts, notice+" (counted as denied).")
	}
	return strings.Join(parts, " ")
}
