package tools

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// foldPath is a path without letter case, coarser than any volume compares
// names: the walk asks about an entry too many then, never about one too few.
func foldPath(path string) string { return strings.ToLower(strings.ToUpper(path)) }

// nameRules collects the paths the rules and the checkout name, as given and
// links followed. Another program can put a new file or folder there while the
// walk runs, so an entry at one of them is asked about whatever it is.
func (w *WalkRules) nameRules() {
	w.names = map[string]struct{}{}
	operator, resolved := "", "" // the operator's project as OperatorPath spells it, and where that is
	if checkout := w.call.checkout; checkout != "" {
		operator = foldPath(w.call.operator(checkout))
		resolved, _ = pathid.ResolveLenient(w.call.operator(checkout))
		resolved = foldPath(resolved)
		real, _ := pathid.ResolveLenient(checkout)
		w.names[foldPath(real)] = struct{}{}
	}
	for _, point := range w.points {
		for _, path := range []string{point.raw, point.path} {
			name := foldPath(path)
			w.names[name] = struct{}{}
			if below, inside := strings.CutPrefix(name, resolved); operator != resolved && inside &&
				(below == "" || below[0] == filepath.Separator) {
				w.names[operator+below] = struct{}{}
			}
		}
	}
}

// named reports whether a rule names the path of an entry, by its own path or
// by the one the operator's rules see.
func (w *WalkRules) named(real string) bool {
	if _, ok := w.names[foldPath(real)]; ok {
		return true
	}
	seen := w.call.operator(real)
	if seen == real {
		return false
	}
	_, ok := w.names[foldPath(seen)]
	return ok
}

// identified reports whether an entry is what a rule was about when the walk
// began, under whatever name it has now.
func (w *WalkRules) identified(real string, info fs.FileInfo) bool {
	if w.same(info) {
		return true
	}
	seen := w.call.operator(real)
	if seen == real {
		return false
	}
	info, _ = os.Stat(seen)
	return w.same(info)
}

func (w *WalkRules) same(info fs.FileInfo) bool {
	for i := range w.points {
		if point := w.points[i].info; point != nil && info != nil && info.IsDir() == point.IsDir() && os.SameFile(info, point) {
			return true
		}
	}
	return false
}
