package fs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"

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

// statRead reads path's metadata for a read tool. At the Project tier it goes
// the way the boundary reaches every path, every link on the way proven local
// before it is followed, never the path by name.
func statRead(ctx context.Context, path string) (fs.FileInfo, error) {
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		return boundary.Stat(path)
	}
	return os.Stat(path)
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

// boundedWalk walks a list or search tree. At the Project tier every folder
// is opened and proven inside the read boundary before it is enumerated, and
// everything below it (entries, metadata, files, subfolders) is reached
// through that folder's handle, never by name again. Every entry is checked
// before the walk descends into it, reads its metadata or opens it. A nil
// boundary (any tier but Project) walks as filepath.WalkDir does.
type boundedWalk struct {
	boundary *tools.ReadBoundary
	root     string
	dirs     map[string]*tools.DirHandle
	refused  int
	first    tools.ReadVerdict
}

func newBoundedWalk(ctx context.Context, root string) *boundedWalk {
	return &boundedWalk{boundary: tools.ReadBoundaryFrom(ctx), root: root, dirs: map[string]*tools.DirHandle{}}
}

// walkItem is one entry the walk hands its caller: whether the boundary
// admitted it, and how to read it.
type walkItem struct {
	walk     *boundedWalk
	ctx      context.Context
	action   string
	path     string
	admitted bool
	verdict  tools.ReadVerdict
	dir      *tools.DirHandle // the folder holding the entry, nil for the walk root
	info     fs.FileInfo      // the entry's own metadata, read through dir
}

// testHookBeforeEnumerate runs after a folder is opened and proven and
// before its entries are read; tests swap the folder there.
var testHookBeforeEnumerate func(path string)

// errEntryDenied is an entry whose open or metadata read the boundary refused.
var errEntryDenied = errors.New("refused by the project read boundary")

// Admitted reports whether the boundary allows the entry.
func (it walkItem) Admitted() bool { return it.admitted }

// Info is the entry's metadata. For a plain file it is the metadata the
// boundary decided on, read through the verified folder; a link the boundary
// admitted is opened through the boundary and its target's metadata read from
// the open file.
func (it walkItem) Info() (fs.FileInfo, error) {
	if it.walk.boundary == nil {
		return os.Stat(it.path)
	}
	if it.info != nil && it.info.Mode().IsRegular() {
		return it.info, nil
	}
	file, opened, err := it.Open()
	if err != nil {
		return nil, err
	}
	if !opened {
		return nil, errEntryDenied
	}
	defer file.Close()
	return file.Stat()
}

// Open opens the entry. opened is false when the boundary refused the file
// actually opened (it changed after the check); that counts as a refusal.
func (it walkItem) Open() (*os.File, bool, error) {
	w := it.walk
	if w.boundary == nil {
		file, err := os.Open(it.path)
		return file, true, err
	}
	var file *os.File
	var opened tools.ReadVerdict
	var err error
	if it.dir != nil && it.info != nil && it.info.Mode().IsRegular() {
		file, opened, err = it.dir.OpenFile(it.info.Name(), it.path, it.verdict)
	} else {
		file, opened, err = w.boundary.OpenVerdict(it.verdict, it.path)
	}
	if err != nil {
		return nil, true, err
	}
	if file == nil {
		w.deny(it.ctx, it.action, it.path, opened, "fs."+it.action+" skipped a file that changed outside the read boundary")
		return nil, false, nil
	}
	return file, true, nil
}

func (w *boundedWalk) deny(ctx context.Context, action, path string, verdict tools.ReadVerdict, message string) {
	if w.refused == 0 {
		w.first = verdict
	}
	w.refused++
	slog.DebugContext(ctx, message, append([]any{"module", fsModule, "action", action, "path", path}, verdict.Attrs()...)...)
}

// Walk calls fn for the root and every entry below it, in the order and with
// the SkipDir and SkipAll meanings of filepath.WalkDir. An entry the boundary
// refuses is handed to fn once with Admitted false and is never descended
// into or read. err is an entry the walk could not read.
func (w *boundedWalk) Walk(ctx context.Context, action string, fn func(path string, entry fs.DirEntry, err error, item walkItem) error) error {
	if w.boundary == nil {
		return filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, err error) error {
			return fn(path, entry, err, walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true})
		})
	}
	info, err := w.boundary.Lstat(w.root)
	if err != nil {
		return fn(w.root, nil, err, walkItem{walk: w, ctx: ctx, action: action, path: w.root})
	}
	entry := fs.FileInfoToDirEntry(info)
	verdict := w.boundary.Check(w.root)
	item := walkItem{walk: w, ctx: ctx, action: action, path: w.root, admitted: verdict.Allowed, verdict: verdict}
	if !verdict.Allowed {
		w.deny(ctx, action, w.root, verdict, "fs."+action+" skipped an entry outside the read boundary")
		return ignoreSkip(fn(w.root, entry, nil, item))
	}
	if !entry.IsDir() {
		return ignoreSkip(fn(w.root, entry, nil, item))
	}
	dir, opened, err := w.boundary.OpenDir(verdict, w.root)
	if err != nil {
		return ignoreSkip(fn(w.root, entry, err, walkItem{walk: w, ctx: ctx, action: action, path: w.root}))
	}
	if dir == nil {
		w.deny(ctx, action, w.root, opened, "fs."+action+" skipped a folder that changed outside the read boundary")
		item.admitted, item.verdict = false, opened
		return ignoreSkip(fn(w.root, entry, nil, item))
	}
	return ignoreSkip(w.walkDir(ctx, action, w.root, entry, dir, fn))
}

func ignoreSkip(err error) error {
	if err == filepath.SkipDir || err == filepath.SkipAll {
		return nil
	}
	return err
}

func (w *boundedWalk) walkDir(ctx context.Context, action, path string, entry fs.DirEntry, dir *tools.DirHandle,
	fn func(string, fs.DirEntry, error, walkItem) error) error {
	defer dir.Close()
	w.dirs[path] = dir
	defer delete(w.dirs, path)
	self := walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true, verdict: dir.Verdict()}
	if err := fn(path, entry, nil, self); err != nil {
		if err == filepath.SkipDir {
			return nil
		}
		return err
	}
	if testHookBeforeEnumerate != nil {
		testHookBeforeEnumerate(path)
	}
	entries, err := dir.ReadDir()
	if err != nil {
		if err := fn(path, entry, err, self); err != nil && err != filepath.SkipDir {
			return err
		}
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, child := range entries {
		childPath := filepath.Join(path, child.Name())
		info, err := dir.Lstat(child.Name())
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var result error
		switch {
		case err != nil:
			result = fn(childPath, child, err, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
		default:
			verdict := w.boundary.CheckEntry(dir.Verdict(), childPath, info)
			item := walkItem{walk: w, ctx: ctx, action: action, path: childPath, admitted: verdict.Allowed, verdict: verdict, dir: dir, info: info}
			if !verdict.Allowed {
				w.deny(ctx, action, childPath, verdict, "fs."+action+" skipped an entry outside the read boundary")
				result = fn(childPath, child, nil, item)
				break
			}
			if !(info.IsDir() && info.Mode().Type() == fs.ModeDir) {
				result = fn(childPath, child, nil, item)
				break
			}
			sub, opened, openErr := dir.OpenSubdir(child.Name(), childPath, verdict)
			switch {
			case openErr != nil:
				result = fn(childPath, child, openErr, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
			case sub == nil:
				w.deny(ctx, action, childPath, opened, "fs."+action+" skipped a folder that changed outside the read boundary")
				item.admitted, item.verdict = false, opened
				result = fn(childPath, child, nil, item)
			default:
				result = w.walkDir(ctx, action, childPath, child, sub, fn)
			}
		}
		if result == filepath.SkipDir {
			if child.IsDir() {
				continue
			}
			return nil
		}
		if result != nil {
			return result
		}
	}
	return nil
}

// ignoreOpener opens a .gitignore the walk's rules come from. At the Project
// tier a .gitignore that leads outside the boundary is not read; the walk
// then has no rules from it, and the refusal is logged with its cause.
func (w *boundedWalk) ignoreOpener(ctx context.Context, action string) func(string) (*os.File, error) {
	if w.boundary == nil {
		return os.Open
	}
	return func(path string) (*os.File, error) {
		var file *os.File
		var verdict tools.ReadVerdict
		var err error
		if dir, ok := w.dirs[filepath.Dir(path)]; ok {
			// The folder is open and proven: read its .gitignore through it.
			info, statErr := dir.Lstat(filepath.Base(path))
			if statErr != nil {
				return nil, statErr
			}
			entry := w.boundary.CheckEntry(dir.Verdict(), path, info)
			if !entry.Allowed {
				file, verdict = nil, entry
			} else if info.Mode().IsRegular() {
				file, verdict, err = dir.OpenFile(filepath.Base(path), path, entry)
			} else {
				file, verdict, err = w.boundary.OpenVerdict(entry, path)
			}
		} else {
			file, verdict, err = w.boundary.Open(path)
		}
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
