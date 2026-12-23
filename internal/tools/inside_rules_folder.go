package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// insideFolder is the folder a recursive delete or a move takes, looked into
// through the open folder that holds it.
type insideFolder struct {
	dir   *DirHandle
	name  string
	info  os.FileInfo   // the folder
	above []os.FileInfo // the folders above it
	open  *os.Root      // the folder itself, once something in it is looked at
	// chain is what the names of last are, the path entries was last asked for.
	last  string
	chain []os.FileInfo
}

func (f *insideFolder) close() {
	if f.open != nil {
		_ = f.open.Close()
	}
}

// still reports that the folder is where its path leads.
func (f *insideFolder) still() bool {
	now, err := f.dir.root.Lstat(f.name)
	return err == nil && os.SameFile(now, f.info) && f.dir.IsStillAt(f.dir.verdict.Path)
}

func (f *insideFolder) folder() (*os.Root, error) {
	if f.open == nil {
		root, err := openEntry(f.dir.root, f.name, f.info)
		if err != nil {
			return nil, err
		}
		f.open = root
	}
	return f.open, nil
}

// openEntry opens the folder name of root, which must be the one seen as info.
func openEntry(root *os.Root, name string, info os.FileInfo) (*os.Root, error) {
	sub, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if self, err := sub.Lstat("."); err != nil || !os.SameFile(self, info) {
		_ = sub.Close()
		return nil, errors.Join(ErrInsideReplaced, err)
	}
	return sub, nil
}

// entries is what each name of rel is, a link not followed, up to the first
// that is missing or no folder.
func (f *insideFolder) entries(rel string) ([]os.FileInfo, error) {
	if f.chain != nil && f.last == rel {
		return f.chain, nil
	}
	at, err := f.folder()
	if err != nil {
		return nil, err
	}
	defer func() {
		if at != f.open {
			_ = at.Close()
		}
	}()
	chain := []os.FileInfo{}
	names := strings.Split(rel, string(filepath.Separator))
	for i, name := range names {
		info, err := at.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, err
		}
		chain = append(chain, info)
		if i == len(names)-1 || !info.IsDir() {
			break
		}
		next, err := openEntry(at, name, info)
		if err != nil {
			return nil, err
		}
		if at != f.open {
			_ = at.Close()
		}
		at = next
	}
	f.last, f.chain = rel, chain
	return chain, nil
}

// holds reports an entry of the folder itself, not one behind a link in it. One
// that cannot be looked at counts.
func (f *insideFolder) holds(rel string) bool {
	chain, err := f.entries(rel)
	return err != nil || len(chain) == strings.Count(rel, string(filepath.Separator))+1
}

// eachEntry hands fn every entry of an open folder until it returns false.
func eachEntry(ctx context.Context, root *os.Root, below string, fn func(rel string, info fs.FileInfo) bool) (more bool, err error) {
	listed, identified, err := pathid.ListAt(root)
	if err != nil {
		return false, err
	}
	for _, entry := range listed {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		var info fs.FileInfo
		if identified {
			info, err = entry.Info()
		} else {
			info, err = root.Lstat(entry.Name())
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		rel := filepath.Join(below, entry.Name())
		if !fn(rel, info) {
			return false, nil
		}
		if !info.IsDir() || leadsElsewhere(info) {
			continue
		}
		sub, err := openEntry(root, entry.Name(), info)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		more, err := eachEntry(ctx, sub, rel, fn)
		_ = sub.Close()
		if err != nil || !more {
			return false, err
		}
	}
	return true, nil
}

// covers is pathid.Covers for the rules and what is in the folder, by what was
// found when the rules were looked up and by the folder itself: whatever its
// path leads to by now, a rule about something in it stays about that.
func (w *insideRules) covers(rulePath, callPath string) bool {
	rel := spelledBelow(w.root, callPath)
	at := slices.IndexFunc(w.points, func(point rulePoint) bool { return point.raw == filepath.Clean(rulePath) })
	if rel == "" || at < 0 {
		return pathid.Covers(rulePath, callPath)
	}
	point := w.points[at]
	if spelledIn(callPath, point.path) || spelledIn(callPath, w.own[at]) {
		return true
	}
	if point.info == nil {
		return spelledIn(callPath, point.raw)
	}
	is := func(info os.FileInfo) bool { return os.SameFile(info, point.info) }
	chain, err := w.entries(rel)
	if is(w.info) || slices.ContainsFunc(w.above, is) || slices.ContainsFunc(chain, is) {
		return true
	}
	if err != nil {
		return pathid.Covers(rulePath, callPath)
	}
	return len(chain) > 0 && w.links[at] != nil && os.SameFile(w.links[at], chain[len(chain)-1]) // a link is itself, not where it leads
}

func spelledIn(path, folder string) bool { return path == folder || spelledBelow(folder, path) != "" }

// spelledBelow is path relative to the folder by its spelling, empty when it is
// not inside.
func spelledBelow(folder, path string) string {
	if !strings.HasSuffix(folder, string(filepath.Separator)) {
		folder += string(filepath.Separator)
	}
	if rel, inside := strings.CutPrefix(path, folder); inside {
		return rel
	}
	return ""
}

// foldersAbove is the folder at path and every one above it.
func foldersAbove(path string) []os.FileInfo {
	var above []os.FileInfo
	for ; ; path = filepath.Dir(path) {
		if info := folderIdentity(path); info != nil {
			above = append(above, info)
		}
		if filepath.Dir(path) == path {
			return above
		}
	}
}

// openNow opens the folder path leads to now.
func openNow(path string) (*DirHandle, error) {
	seen := CallPlace{named: true}
	real, info := seen.look(path)
	dir, ok, err := openRecorded(&decidedSpot{folder: real, holds: info, unnamed: !seen.named})
	if err == nil && !ok {
		err = ErrInsideReplaced
	}
	return dir, err
}
