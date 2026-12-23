package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// walkPlace is where a path of a list or search led when the rules decided it.
// The Project tier's read boundary records the same (decideOn).
type walkPlace struct {
	lexical, path string
	info          os.FileInfo
}

// walkDecides has a list or search with path rules and no boundary record where
// raw leads: the rules are matched with that place, and the walk starts nowhere
// else. A delete or move is decided about every path it names.
func walkDecides(ctx context.Context, resource Resource, roots []string) {
	call := walkCallFrom(ctx)
	if call == nil || call.action != "list" && call.action != "search" || resource.Kind != "path" || ReadBoundaryFrom(ctx) != nil || !HasPathRules(ctx) {
		return
	}
	lexical := lexicalScope(resource.Primary, roots)
	if lexical == "" || call.placeOf(lexical) != nil {
		return // one call has one decision about a path
	}
	path := scopePath(resource.Primary, roots)
	call.places = append(call.places, &walkPlace{lexical: lexical, path: path, info: folderIdentity(path)})
}

func (c *walkCall) placeOf(lexical string) *walkPlace {
	if c != nil && lexical != "" {
		for _, place := range c.places {
			if samePath(place.lexical, lexical) {
				return place
			}
		}
	}
	return nil
}

// lexicalScope is raw as the fs tools name it, links not followed; empty when
// that depends on more than the call.
func lexicalScope(raw string, roots []string) string {
	if strings.HasPrefix(raw, "~") || !filepath.IsAbs(raw) && len(roots) == 0 {
		return ""
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(roots[0], raw)
	}
	return filepath.Clean(raw)
}

// OpenRoot opens the folder the walk starts in. ok is false when it is not the
// one the call was decided about, or no longer where it was.
func (w *WalkRules) OpenRoot() (dir *DirHandle, ok bool, err error) {
	// This way another program can still rename the folder on Windows. It does
	// not go to the network, which a call without a boundary may.
	root, err := pathid.OpenRootLocal(w.root)
	if err != nil {
		root, err = os.OpenRoot(w.root)
	}
	if err != nil {
		return nil, true, err
	}
	self, err := root.Open(".")
	if err == nil {
		ok = w.isRoot(self)
		_ = self.Close()
	}
	if err != nil || !ok {
		_ = root.Close()
		return nil, err != nil, err
	}
	return &DirHandle{root: root, verdict: ReadVerdict{Allowed: true, Path: w.root}}, true, nil
}

// OpenRootFile opens a root that is not a folder.
func (w *WalkRules) OpenRootFile(raw string) (file *os.File, ok bool, err error) {
	if file, err = os.Open(raw); err != nil {
		return nil, true, err
	}
	if !w.isRoot(file) {
		_ = file.Close()
		return nil, false, nil
	}
	return file, true, nil
}

// LookRoot is the metadata of a root that is not a folder.
func (w *WalkRules) LookRoot(raw string) (info os.FileInfo, ok bool, err error) {
	if info, err = os.Stat(raw); err != nil {
		return nil, true, err
	}
	os.SameFile(info, info) // see folderIdentity
	return info, scopePath(raw, nil) == w.root && w.holdsRoot(info), nil
}

func (w *WalkRules) isRoot(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	if path, err := finalPathOf(file); err != nil || path != w.root {
		// The system can spell the path of an open file in another way.
		if now := folderIdentity(w.root); scopePath(w.root, nil) != w.root || now == nil || !os.SameFile(now, info) {
			return false
		}
	}
	return w.holdsRoot(info)
}

// holdsRoot reports whether what is at the root is what was decided about. A
// file another program has saved anew since is decided again, and so is a root
// no decision was recorded for.
func (w *WalkRules) holdsRoot(info os.FileInfo) bool {
	if w.place != nil && sameEntry(w.place.info, info) {
		return true
	}
	if w.place != nil && (w.place.info == nil || !w.place.info.Mode().IsRegular() || !info.Mode().IsRegular()) {
		return false
	}
	return w.decide(w.root)
}

// OpenShown opens a file outside the folders the walk holds open. The rules
// decide about what was opened, by the system's own path for it.
func (w *WalkRules) OpenShown(path string) (file *os.File, ok bool, err error) {
	if file, err = os.Open(path); err != nil {
		return nil, true, err
	}
	real, err := finalPathOf(file)
	if err == nil {
		var info os.FileInfo
		if info, err = file.Stat(); err == nil && w.ShowsLink(real, info) {
			return file, true, nil
		}
	}
	_ = file.Close()
	return nil, false, err
}
