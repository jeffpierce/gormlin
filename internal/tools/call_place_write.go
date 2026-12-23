package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A change with no read boundary that path rules can decide works as a Project
// change does: in the recorded folder, opened once and proven to be it, on
// entries named relative to that handle. Its DirHandle has a nil boundary, so
// nothing has to be inside a project, no sign-in file is refused, and a link to
// the network is followed.

// decideEntry records the last name of the path itself, a link not followed,
// which is what a delete and a move act on.
func (p *CallPlace) decideEntry(unfollowed bool) {
	real := &decidedSpot{path: p.Path, folder: p.Folder, info: p.Info, holds: p.FolderInfo, unnamed: !p.folderNamed, again: p.renew}
	place := &decidedPlace{lexical: p.lexical, real: real, unfollowed: unfollowed}
	p.change = place
	if p.Info != nil && p.Path == p.lexical {
		place.entry = real
		return
	}
	entry := &decidedSpot{path: p.Path, folder: p.Folder, holds: p.FolderInfo, unnamed: real.unnamed}
	if p.Info != nil {
		seen, path := CallPlace{named: true}, systemName(p.lexical)
		entry.folder, entry.holds = seen.look(filepath.Dir(path))
		entry.path, entry.unnamed = filepath.Join(entry.folder, filepath.Base(path)), !seen.named
	}
	if info, err := os.Lstat(entry.path); err == nil {
		os.SameFile(info, info) // see folderIdentity
		entry.info = info
	}
	switch {
	case sameEntry(entry.info, p.Info) && strings.EqualFold(entry.path, p.Path):
		place.entry = real
	case unfollowed:
		place.entry = entry
	}
}

// matchedPaths are the real paths the rules are matched with for the path. A call
// that acts on a link is about the link's own place.
func matchedPaths(p *CallPlace) []string {
	if p.change.actsOnLink() {
		return []string{p.change.entry.path}
	}
	if p.change != nil && p.change.unfollowed && p.change.entry.path != p.Path {
		return []string{p.Path, p.change.entry.path}
	}
	return []string{p.Path}
}

// allowedNow asks the rules about the call again, with now at this path.
func (p *CallPlace) allowedNow(now os.FileInfo) bool {
	at, seen := *p, seenAt{}
	at.Info = now
	at.addTo(seen)
	for _, place := range p.call.places {
		if place != p {
			place.addTo(seen)
		}
	}
	return p.call.allows(p.call.evaluateBy(seen.covers, p.held, p.reads, p.paths...))
}

// renew takes a file another program put in the place of the decided one, as
// savedAnew does, for the decided one from then on.
func (p *CallPlace) renew(now os.FileInfo) bool {
	if !p.savedAnew(now, p.allowedNow) {
		return false
	}
	p.Info, p.change.real.info = now, now
	return true
}

// refusal is why nothing is done with raw.
func (p *CallPlace) refusal(raw string) ReadVerdict {
	if p.undecided {
		return ReadVerdict{Path: p.Path, PathClass: ReadPathOutside, Rule: ReadRulePermission, Reason: quoted(raw) + readRuledOutWords,
			Cause: "the call was not decided about this path, and the rules do not allow it"}
	}
	return replacedVerdict(raw, p.Path, notTheDecidedPlace).ByRules()
}

// ByRules words a refusal of a folder without a boundary for a call that no
// project holds.
func (v ReadVerdict) ByRules() ReadVerdict {
	if v.Rule == ReadRuleBoundary {
		v.Rule = ReadRulePermission
		v.Reason = strings.TrimPrefix(v.Reason, replacedPrefix)
	}
	return v
}

// DecidedByRules reports a call with no read boundary that path rules can
// decide, or did decide about path.
func DecidedByRules(ctx context.Context, path string) bool {
	call := walkCallFrom(ctx)
	return call != nil && (call.held || call.placeOf(filepath.Clean(path)) != nil || HasPathRules(ctx))
}

// changePlace is the place of path that a change was decided about, or where it
// is now for one the decision did not name.
func (c *walkCall) changePlace(path string) *CallPlace {
	for _, place := range c.places {
		if place.change != nil && samePath(place.lexical, path) {
			return place
		}
	}
	for _, place := range c.places { // a write names what the links led to
		if place.change != nil && place.Path == path {
			return place
		}
	}
	place := placeAt(path)
	place.decideEntry(true)
	place.call, place.undecided = c, true
	place.paths, place.held = matchedPaths(place), c.heldBy(place.change)
	return place
}

// FollowDecided is where a write to path goes, links followed. It must still be
// the place the rules decided about.
func FollowDecided(ctx context.Context, path string) (ReadVerdict, error) {
	path = filepath.Clean(path)
	place := walkCallFrom(ctx).changePlace(path)
	if place.Info == nil {
		if _, err := os.Lstat(place.Path); err == nil && place.change.entry == nil {
			if _, err = filepath.EvalSymlinks(path); err != nil {
				return ReadVerdict{}, err // a link that led nowhere from the start
			}
		}
	}
	now := placeAt(place.lexical)
	if place.undecided && !place.allowedNow(now.Info) || now.Path != place.Path || !sameEntry(now.Info, place.Info) && !place.renew(now.Info) {
		return place.refusal(path), nil
	}
	return ReadVerdict{Allowed: true, Path: place.Path}, nil
}

// OpenDecidedFolder is OpenWriteFolder for a call that DecidedByRules reports.
func OpenDecidedFolder(ctx context.Context, path string) (*WriteFolder, ReadVerdict, error) {
	path = filepath.Clean(path)
	call := walkCallFrom(ctx)
	call.held = true
	place := call.changePlace(path)
	spot := place.change.entry
	if spot == nil || place.lexical != path && place.Path == path {
		spot = place.change.real
	}
	name := filepath.Base(spot.path)
	if filepath.Dir(spot.path) == spot.path || !filepath.IsLocal(name) {
		return nil, ReadVerdict{}, &os.PathError{Op: "open", Path: path, Err: fs.ErrInvalid}
	}
	if place.undecided && !place.allowedNow(place.Info) {
		return nil, place.refusal(path), nil
	}
	dir, ok, err := openRecorded(spot)
	if !ok {
		return nil, place.refusal(path), nil
	}
	if err != nil {
		return nil, ReadVerdict{}, err
	}
	out := &WriteFolder{Dir: dir, Name: name, path: path, decided: &decidedEntry{name: name, spot: spot, place: place.change}}
	// The folders between can have been made since.
	below, err := filepath.Rel(spot.folder, filepath.Dir(spot.path))
	if err != nil {
		_ = dir.Close()
		return nil, ReadVerdict{}, err
	}
	for names := splitPath(below); len(names) > 0; names = names[1:] {
		info, err := out.Dir.root.Lstat(names[0])
		if errors.Is(err, fs.ErrNotExist) {
			out.Missing = names
			break
		}
		sub, verdict := (*DirHandle)(nil), ReadVerdict{}
		if err == nil {
			sub, verdict, err = out.Dir.enter(names[0], path, info)
		}
		_ = out.Dir.Close()
		if sub == nil {
			return nil, verdict, err
		}
		out.Dir = sub
	}
	// The path must lead here still, also by its links.
	if above := filepath.Dir(systemName(path)); above != filepath.Dir(spot.path) && placeAt(above).Path != filepath.Dir(spot.path) {
		_ = out.Dir.Close()
		return nil, place.refusal(path), nil
	}
	if len(out.Missing) == 0 {
		return out.checkEntry()
	}
	return out, out.Dir.verdict, nil
}

// Replaced is the refusal of raw when the open folder, or the entry in it, is no
// longer where the permission decision saw it.
func (d *DirHandle) Replaced(raw string) ReadVerdict {
	return replacedVerdict(raw, d.verdict.Path, notTheDecidedPlace)
}

// openRecorded opens the folder of a spot. ok is false when another one is
// there, or none.
func openRecorded(spot *decidedSpot) (dir *DirHandle, ok bool, err error) {
	if spot.holds == nil {
		return nil, false, nil
	}
	root, err := openRealRoot(spot.folder)
	if err != nil {
		return nil, sameEntry(spot.holds, folderIdentity(spot.folder)), err
	}
	self, err := root.Open(".")
	if err == nil {
		var info os.FileInfo
		if info, err = self.Stat(); err == nil {
			real, unnamed := finalPathOf(self)
			ok = os.SameFile(info, spot.holds) &&
				(unnamed == nil && real == spot.folder || spot.unnamed && scopePath(spot.folder, nil) == spot.folder)
		}
		_ = self.Close()
	}
	if err != nil || !ok {
		_ = root.Close()
		return nil, err != nil, err
	}
	return &DirHandle{root: root, verdict: ReadVerdict{Allowed: true, Path: spot.folder}}, true, nil
}

// openRealRoot opens a folder by its real path. This way another program can
// still rename it on Windows. It does not go to the network, which a call
// without a boundary may.
func openRealRoot(path string) (*os.Root, error) {
	root, err := pathid.OpenRootLocal(path)
	if err != nil {
		root, err = os.OpenRoot(path)
	}
	return root, err
}

// Path is the real path of the entry the folder was opened for.
func (w *WriteFolder) Path() string {
	return filepath.Join(w.Dir.verdict.Path, filepath.Join(w.Missing...), w.Name)
}

func splitPath(rel string) []string {
	if rel == "." || rel == "" {
		return nil
	}
	return strings.Split(rel, string(filepath.Separator))
}

// systemName is path without what the system drops from the end of a name
// (dots and spaces on Windows): the rules see the name that is used.
func systemName(path string) string {
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}
