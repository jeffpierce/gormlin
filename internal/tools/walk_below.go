package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ShownBelow returns the paths inside a folder that is left out where the
// decision changes back, relative to it: what a more exact rule still allows,
// and a worker's checkout. The walk goes to them directly.
func (w *WalkRules) ShownBelow(real string) []string {
	type entry struct {
		rel  string
		info os.FileInfo
	}
	var shown []entry
	for _, rel := range w.ruledBelow(real) {
		info := entryAt(real, rel)
		if info != nil && !slices.ContainsFunc(shown, func(known entry) bool { // one entry, spelled two ways
			return strings.EqualFold(known.rel, rel) && os.SameFile(known.info, info)
		}) && w.decide(filepath.Join(real, rel)) {
			shown = append(shown, entry{rel, info})
		}
	}
	var below []string
	for _, at := range shown {
		if !slices.ContainsFunc(shown, func(above entry) bool {
			return above.info.IsDir() && pathBelow(above.info, filepath.Join(real, at.rel)) != ""
		}) {
			below = append(below, at.rel)
		}
	}
	slices.Sort(below)
	return below
}

// ruledBelow are the places inside the folder real that a rule names, relative
// to it, by their own path or by the one the operator's rules see.
func (w *WalkRules) ruledBelow(real string) []string {
	rels := w.pointsBelow(real)
	if seen := w.call.operator(real); seen != real {
		rels = append(rels, w.pointsBelow(seen)...)
	} else if checkout := w.checkoutBelow(real); checkout != "" {
		for _, rel := range w.pointsBelow(w.call.operator(w.call.checkout)) {
			rels = append(rels, filepath.Join(checkout, rel))
		}
	}
	slices.Sort(rels)
	return slices.Compact(rels)
}
func (w *WalkRules) pointsBelow(folder string) []string {
	var rels []string
	info, err := os.Stat(folder)
	for _, point := range w.points {
		if err == nil {
			if rel := pathBelow(info, point.path); rel != "" {
				rels = append(rels, rel)
			}
			continue
		}
		for _, path := range []string{point.raw, point.path} { // as pathid.Covers, by spelling
			if rel, inside := strings.CutPrefix(path, folder+string(filepath.Separator)); inside {
				rels = append(rels, rel)
			}
		}
	}
	return rels
}

// checkoutBelow is a worker's checkout relative to a folder that holds it, empty
// for any other folder.
func (w *WalkRules) checkoutBelow(folder string) string {
	if w.call.checkout == "" {
		return ""
	}
	info, err := os.Stat(folder)
	if err != nil {
		return ""
	}
	return pathBelow(info, w.call.checkout)
}

// pathBelow is path relative to the folder, by the identity of the folders
// above it; empty when it is not inside.
func pathBelow(folder os.FileInfo, path string) string {
	for below := path; filepath.Dir(below) != below; below = filepath.Dir(below) {
		at := filepath.Dir(below)
		if info, err := os.Stat(at); err == nil && os.SameFile(info, folder) {
			rel, _ := filepath.Rel(at, path)
			return rel
		}
	}
	return ""
}

// entryAt is the entry of the folder at rel, nil when nothing is there or when
// it is a link or lies behind one: that is judged by where it leads.
func entryAt(folder, rel string) os.FileInfo {
	var info os.FileInfo
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		folder = filepath.Join(folder, name)
		var err error
		if info, err = os.Lstat(folder); err != nil || leadsElsewhere(info) {
			return nil
		}
	}
	return info
}
