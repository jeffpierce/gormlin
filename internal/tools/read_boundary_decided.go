package tools

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A permission decision is about the place a path led to when it was made. The
// boundary records that place before the tier and the operator's rules decide,
// both decide on what is recorded, and the call opens nothing else: a path
// that leads to another allowed folder by then, while an Ask waits say, was
// never decided about.

// decidedSpot is one real path: what was there, nil for nothing, and the
// nearest folder above it that existed.
type decidedSpot struct {
	path, folder string
	info, holds  os.FileInfo
	renewed      bool // decided again once, after a program replaced the file
}

// decidedPlace is one path of a call as the decision saw it.
type decidedPlace struct {
	lexical string
	target  ReadVerdict
	real    *decidedSpot // links followed; nil when it leads nowhere allowed
	// entry is the last name itself, a link not followed, which is what a
	// delete and a move act on. For the other actions it is set only when it
	// is no link, so that real is the same place.
	entry      *decidedSpot
	unfollowed bool
}

// decidedEntry is the entry of an open folder a mutation was decided about.
type decidedEntry struct {
	name  string
	spot  *decidedSpot
	place *decidedPlace
}

const notTheDecidedPlace = "the path no longer leads to the file or folder the permission decision was made about"

func (s *decidedSpot) is(info os.FileInfo) bool { return sameEntry(s.info, info) }

func sameEntry(a, b os.FileInfo) bool {
	return a == nil && b == nil || a != nil && b != nil && os.SameFile(a, b)
}

func (b *ReadBoundary) spotAt(path string, info os.FileInfo) *decidedSpot {
	spot := &decidedSpot{path: path, info: info}
	for folder := filepath.Dir(path); ; folder = filepath.Dir(folder) {
		spot.folder, spot.holds = folder, b.stat(folder, false)
		if spot.holds != nil || filepath.Dir(folder) == folder {
			return spot
		}
	}
}

// decideOn records where raw leads, for the decision that follows. A place
// recorded before stays: one call has one decision about a path.
func (b *ReadBoundary) decideOn(raw string, mutates, unfollowed bool) {
	lexical, err := b.lexicalPath(raw)
	if err != nil || b.placeOf(lexical) != nil {
		return
	}
	place := &decidedPlace{lexical: lexical, target: b.Check(raw), unfollowed: unfollowed}
	if place.target.Allowed {
		place.real = b.spotAt(place.target.Path, place.target.checked)
	}
	if mutates {
		b.decideEntry(place)
	}
	b.mu.Lock()
	b.decided = append(b.decided, place)
	b.mu.Unlock()
}

// places is what was recorded; the browser's gate takes from it while the call runs.
func (b *ReadBoundary) places() []*decidedPlace {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*decidedPlace(nil), b.decided...)
}

func (b *ReadBoundary) decideEntry(place *decidedPlace) {
	above := filepath.Dir(place.lexical)
	folder := b.Check(above)
	if above == place.lexical || !folder.Allowed {
		return
	}
	path := filepath.Join(folder.Path, filepath.Base(place.lexical))
	info, err := localFS.lstat(path)
	if err != nil {
		info = nil
	}
	spot := b.spotAt(path, info)
	switch {
	case place.real != nil && place.real.path == path && place.real.is(info):
		place.entry = place.real
	case place.unfollowed || place.real != nil && info != nil && !leadsElsewhere(info) && place.real.is(info):
		place.entry = spot
	}
}

func (b *ReadBoundary) placeOf(lexical string) *decidedPlace {
	for _, place := range b.places() {
		if samePath(place.lexical, lexical) {
			return place
		}
	}
	return nil
}

// samePath is one spelling; Chromium writes a drive letter its own way.
func samePath(a, b string) bool {
	drive := len(filepath.VolumeName(a))
	return a == b || drive == 2 && len(a) == len(b) && strings.EqualFold(a[:2], b[:2]) && a[2:] == b[2:]
}

// decisionVerdict is the verdict recorded for raw, or a new one.
func (b *ReadBoundary) decisionVerdict(raw string) ReadVerdict {
	if lexical, err := b.lexicalPath(raw); err == nil {
		if place := b.placeOf(lexical); place != nil {
			return place.target
		}
	}
	return b.Check(raw)
}

// decidedPaths are the real paths a rule must be matched with for raw.
func (b *ReadBoundary) decidedPaths(raw string, roots []string) []string {
	lexical, err := b.lexicalPath(raw)
	place := b.placeOf(lexical)
	if err != nil || place == nil {
		return []string{scopePath(raw, roots)}
	}
	var paths []string
	if place.real != nil {
		paths = append(paths, place.real.path)
	} else {
		paths = append(paths, scopePath(raw, roots))
	}
	if place.unfollowed && place.entry != nil && place.entry.path != paths[0] {
		paths = append(paths, place.entry.path)
	}
	return paths
}

// CheckDecided is Check for a path the call opens: it must lead to the place
// the decision was made about, or be inside it. With no decision recorded it
// is Check.
func (b *ReadBoundary) CheckDecided(raw string) ReadVerdict {
	verdict := b.Check(raw)
	if !verdict.Allowed || len(b.places()) == 0 {
		return verdict
	}
	lexical, err := b.lexicalPath(raw)
	if err != nil {
		return replacedVerdict(raw, verdict.Path, err.Error())
	}
	if place := b.placeOf(lexical); place != nil {
		return b.hold(place, raw, verdict)
	}
	for _, place := range b.places() {
		if pathid.Within(lexical, place.lexical) {
			return b.holdBelow(place, raw, lexical, verdict)
		}
	}
	return replacedVerdict(raw, verdict.Path, "the permission decision was not made about this path")
}

func (b *ReadBoundary) hold(place *decidedPlace, raw string, verdict ReadVerdict) ReadVerdict {
	spot := place.real
	if spot == nil || verdict.Path != spot.path || !spot.is(verdict.checked) && !b.decideAgain(spot, verdict.checked) {
		return replacedVerdict(raw, verdict.Path, notTheDecidedPlace)
	}
	verdict.decided = true
	return verdict
}

// holdBelow follows raw from the decided folder's own handle: what the names
// below it lead to there must be what raw leads to.
func (b *ReadBoundary) holdBelow(place *decidedPlace, raw, lexical string, verdict ReadVerdict) ReadVerdict {
	refused := replacedVerdict(raw, verdict.Path, notTheDecidedPlace)
	folder := b.Check(place.lexical)
	if folder.Allowed {
		folder = b.hold(place, place.lexical, folder)
	}
	if !folder.Allowed {
		return refused
	}
	if folder.missing != nil && verdict.checked == nil {
		return verdict // nothing is there, so nothing is opened
	}
	dir, _, err := b.OpenDir(folder, place.lexical)
	if err != nil || dir == nil {
		return refused
	}
	defer dir.Close()
	below, err := filepath.Rel(place.lexical, lexical)
	if err != nil {
		return refused
	}
	if info, err := dir.leadsTo(below); err != nil || !sameEntry(info, verdict.checked) {
		return refused
	}
	verdict.decided = true
	return verdict
}

// decideAgain is for a file another program put in the place of the decided
// one, as many editors save: in the same folder and still allowed by the same
// rules, it is the file the decision meant. Once for each path.
func (b *ReadBoundary) decideAgain(spot *decidedSpot, now os.FileInfo) bool {
	plain := func(info os.FileInfo) bool { return info == nil || info.Mode().IsRegular() }
	if spot.renewed || !plain(spot.info) || !plain(now) || spot.holds == nil || !sameEntry(b.stat(spot.folder, false), spot.holds) {
		return false
	}
	for _, allowed := range b.again {
		if !allowed() {
			return false
		}
	}
	if !sameEntry(b.stat(spot.path, false), now) {
		return false
	}
	spot.renewed, spot.info = true, now
	slog.Info("tool file replaced since the permission decision was decided again", "module", "tools", "receipt", true,
		"operation_id", b.operation, "decision", "allowed", "cause", "another program replaced the file in the same folder", "path", boundedTarget(spot.path), "exists", now != nil)
	return true
}

// decidedWrite finds what a mutation of path was decided about. ok is false
// when the call has a decision and it was not about path.
func (b *ReadBoundary) decidedWrite(path string) (entry *decidedEntry, ok bool) {
	places := b.places()
	for _, place := range places {
		if place.lexical == path && place.entry != nil {
			return &decidedEntry{name: filepath.Base(path), spot: place.entry, place: place}, true
		}
	}
	for _, place := range places {
		if place.real != nil && place.real.path == path {
			return &decidedEntry{name: filepath.Base(path), spot: place.real, place: place}, true
		}
	}
	return nil, len(places) == 0
}

// inDecidedFolder reports whether w works at the decided path: folder, where
// its open folder is, is the decided one, or one made in it since.
func (b *ReadBoundary) inDecidedFolder(w *WriteFolder, folder string) bool {
	spot := w.decided.spot
	if filepath.Join(folder, filepath.Join(w.Missing...), w.Name) != spot.path {
		return false
	}
	if folder != spot.folder {
		return len(folder) > len(spot.folder) && spot.holds != nil && sameEntry(b.stat(spot.folder, false), spot.holds)
	}
	self, err := w.Dir.root.Lstat(".")
	return err == nil && spot.holds != nil && os.SameFile(self, spot.holds)
}

// boundaryDecides has the call's boundary record the paths the decision is
// about; Decide finds it in the context it returns.
func boundaryDecides(ctx context.Context, family, action string, args map[string]any, resource Resource) context.Context {
	boundary := ReadBoundaryFrom(ctx)
	if boundary == nil {
		return context.WithValue(ctx, tierReadBoundaryKey{}, boundary)
	}
	boundary.operation = string(ExecutionContextFrom(ctx).OperationID)
	switch {
	case resource.Kind == "path":
		mutates := ActionClass(family, action) != ActionRead
		// A link at the end is followed by a write that may replace a file and
		// by both ends of a copy that may; every other mutation acts on it.
		copied, _ := args["copy"].(bool)
		replaces, given := args["overwrite"].(bool)
		moves := family == "fs" && action == "move"
		unfollowed := family == "fs" && (action == "delete" || action == "write" && given && !replaces) || moves && !copied
		boundary.decideOn(resource.Primary, mutates, unfollowed)
		if resource.Secondary != "" {
			boundary.decideOn(resource.Secondary, mutates, moves && !(copied && replaces))
		}
	case family == "browser" && resource.Kind == "url":
		if path, isFile, err := FileURLPath(resource.Primary); isFile && err == nil {
			boundary.decideOn(path, false, false)
		}
	}
	return context.WithValue(ctx, tierReadBoundaryKey{}, boundary)
}
