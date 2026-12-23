package fs

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/tools"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// boundedWalk walks a list or search tree. At the Project tier every folder
// is opened and proven inside the read boundary before it is enumerated, and
// everything below it (entries, metadata, files, subfolders) is reached
// through that folder's handle, never by name again. Every entry is checked
// before the walk descends into it, reads its metadata or opens it. With a nil
// boundary (any tier but Project) the walk is the same when path rules can
// decide it, with nothing to prove but that what is opened is what was judged;
// without such rules it is filepath.WalkDir.
type boundedWalk struct {
	boundary *tools.ReadBoundary
	root     string
	dirs     map[string]*tools.DirHandle
	refused  int
	replaced int              // entries that were not what the rules decided about
	rules    *tools.WalkRules // nil when no path rule can decide the walk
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
	info     fs.FileInfo      // the entry's own metadata, read through dir; nil when not looked at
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
	if it.walk.ruled() {
		return it.look()
	}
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
	if w.ruled() {
		return it.openRuled()
	}
	if w.boundary == nil {
		file, err := os.Open(it.path)
		return file, true, err
	}
	var file *os.File
	var opened tools.ReadVerdict
	var err error
	if it.dir != nil {
		file, opened, err = it.dir.OpenFile(it.info.Name(), it.path, it.verdict)
	} else {
		file, opened, err = w.boundary.OpenVerdict(it.verdict, it.path)
	}
	if err != nil {
		return nil, true, err
	}
	if file == nil {
		w.deny(it.ctx, it.action, it.path, opened)
		return nil, false, nil
	}
	return file, true, nil
}

func (w *boundedWalk) deny(ctx context.Context, action, path string, verdict tools.ReadVerdict) {
	if w.boundary == nil {
		w.leaveReplaced(ctx, action, path)
		return
	}
	w.refused++
	logReadRefusal(ctx, action, verdict)
}

// Walk calls fn for the root and every entry below it, in the order and with
// the SkipDir and SkipAll meanings of filepath.WalkDir. An entry the boundary
// refuses is handed to fn once with Admitted false and is never descended
// into or read. err is an entry the walk could not read.
func (w *boundedWalk) Walk(ctx context.Context, action string, fn func(path string, entry fs.DirEntry, err error, item walkItem) error) error {
	if w.boundary == nil {
		if w.rules = tools.NewWalkRules(ctx, w.root, ""); w.rules != nil {
			defer w.rules.Log(ctx)
			return ignoreSkip(w.walkRuled(ctx, action, fn))
		}
		return filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, err error) error {
			return fn(path, entry, err, walkItem{walk: w, ctx: ctx, action: action, path: path, admitted: true})
		})
	}
	defer func() { w.rules.Log(ctx) }()
	verdict := w.boundary.CheckDecided(w.root)
	if !verdict.Allowed {
		return readRefused(ctx, action, verdict)
	}
	w.rules = tools.NewWalkRules(ctx, w.root, verdict.Path)
	info, err := w.boundary.Lstat(w.root)
	if err != nil {
		return fn(w.root, nil, err, walkItem{walk: w, ctx: ctx, action: action, path: w.root})
	}
	entry := fs.FileInfoToDirEntry(info)
	item := walkItem{walk: w, ctx: ctx, action: action, path: w.root, admitted: true, verdict: verdict}
	if !entry.IsDir() {
		return ignoreSkip(w.walkFile(item, entry, fn))
	}
	dir, opened, err := w.boundary.OpenDir(verdict, w.root)
	if err != nil {
		return ignoreSkip(fn(w.root, entry, err, walkItem{walk: w, ctx: ctx, action: action, path: w.root}))
	}
	if dir == nil {
		return readRefused(ctx, action, opened)
	}
	return ignoreSkip(w.walkDir(ctx, action, w.root, entry, dir, fn))
}

// walkFile hands fn a root that is not a folder. It is read through the folder
// that holds it, as the entries of a walk are, and so are the ignore rules
// beside it; only a file whose folder may not be read is opened by its path.
func (w *boundedWalk) walkFile(item walkItem, entry fs.DirEntry, fn func(string, fs.DirEntry, error, walkItem) error) error {
	folder := filepath.Dir(w.root)
	parent := w.boundary.Check(folder)
	if !parent.Allowed {
		return fn(w.root, entry, nil, item)
	}
	dir, opened, err := w.boundary.OpenDir(parent, folder)
	if err != nil {
		return fn(w.root, entry, err, walkItem{walk: w, ctx: item.ctx, action: item.action, path: w.root})
	}
	if dir == nil {
		return readRefused(item.ctx, item.action, opened)
	}
	defer dir.Close()
	defer w.hold(folder, dir)()
	info, verdict, err := dir.CheckChild(filepath.Base(w.root), w.root)
	if err != nil {
		return fn(w.root, entry, err, walkItem{walk: w, ctx: item.ctx, action: item.action, path: w.root})
	}
	if verdict = item.verdict.Keep(w.root, verdict); !verdict.Allowed {
		return readRefused(item.ctx, item.action, verdict)
	}
	item.verdict, item.dir, item.info = verdict, dir, info
	return fn(w.root, fs.FileInfoToDirEntry(info), nil, item)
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
	defer w.hold(path, dir)()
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
		result := w.walkChild(ctx, action, path, child, dir, fn)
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

func (w *boundedWalk) walkChild(ctx context.Context, action, path string, child fs.DirEntry, dir *tools.DirHandle,
	fn func(string, fs.DirEntry, error, walkItem) error) error {
	childPath := filepath.Join(path, child.Name())
	info, verdict, err := dir.Judge(child, childPath, w.rules.JudgesFiles())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fn(childPath, child, err, walkItem{walk: w, ctx: ctx, action: action, path: childPath})
	}
	return w.visit(ctx, action, childPath, child, dir, info, verdict, fn)
}

// visit hands fn an entry that was checked, and goes into a folder.
func (w *boundedWalk) visit(ctx context.Context, action, childPath string, child fs.DirEntry, dir *tools.DirHandle, info fs.FileInfo, verdict tools.ReadVerdict, fn walkFunc) error {
	item := walkItem{walk: w, ctx: ctx, action: action, path: childPath, admitted: verdict.Allowed, verdict: verdict, dir: dir, info: info}
	if !verdict.Allowed {
		w.deny(ctx, action, childPath, verdict)
		return fn(childPath, child, nil, item)
	}
	// With no boundary a folder of a cloud drive, which is no link, is one too.
	plainFolder := info != nil && info.IsDir() && (w.boundary == nil || info.Mode().Type() == fs.ModeDir)
	shown := w.shows(info, verdict)
	if !shown {
		w.rules.LeaveOut()
		item.admitted = false
		if err := fn(childPath, child, nil, item); err != nil && err != filepath.SkipDir || !plainFolder {
			return err
		}
	}
	if !plainFolder {
		return fn(childPath, child, nil, item)
	}
	var below []tools.Below
	if !shown {
		if below = w.rules.ShownBelow(verdict.Path); len(below) == 0 {
			return nil
		}
	}
	walkJudged(childPath)
	sub, opened, openErr := dir.OpenSubdir(child.Name(), childPath, verdict)
	switch {
	case openErr != nil:
		return w.unopened(childPath, child, openErr, item, fn)
	case sub == nil:
		w.deny(ctx, action, childPath, opened)
		item.admitted, item.verdict = false, opened
		return fn(childPath, child, nil, item)
	case !shown:
		return w.walkBelow(ctx, action, childPath, child, sub, below, fn)
	}
	return w.walkDir(ctx, action, childPath, child, sub, fn)
}
