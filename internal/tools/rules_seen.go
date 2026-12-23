package tools

import (
	"context"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// seenAt is what a call saw at its paths. The rules are matched with that and
// not with what the same names lead to while they are asked: a file put there
// for that moment only would be judged in the place of the one that is used.
type seenAt map[string]os.FileInfo

func (s seenAt) add(path string, info os.FileInfo) {
	if _, known := s[path]; info != nil && !known {
		s[path] = info
	}
}

// covers is pathid.Covers by what was seen. The same path is covered whatever
// is there, also when a rule's path was empty as the call was decided.
func (s seenAt) covers(rulePath, callPath string) bool {
	if spelledIn(callPath, filepath.Clean(rulePath)) {
		return true
	}
	if real, err := pathid.ResolveLenient(rulePath); err == nil && spelledIn(callPath, real) {
		return true
	}
	// A link the call acts on is known as itself, also to a rule that names it.
	if at := s[callPath]; at != nil && leadsElsewhere(at) {
		if own, err := os.Lstat(rulePath); err == nil && os.SameFile(own, at) {
			return true
		}
	}
	return pathid.CoversWith(rulePath, callPath, func(path string) (os.FileInfo, error) {
		if info := s[path]; info != nil {
			return info, nil
		}
		return os.Stat(path)
	})
}

// decidedSeen is what was recorded for the decision on a call.
func decidedSeen(ctx context.Context) seenAt {
	if boundary := ReadBoundaryFrom(ctx); boundary != nil {
		return boundary.seen()
	}
	seen := walkCallFrom(ctx).seen()
	if folder, ok := ctx.Value(decidedFolderKey{}).(*decidedFolder); ok {
		seen.add(folder.path, folder.info)
	}
	return seen
}

func (c *walkCall) seen() seenAt {
	seen := seenAt{}
	if c != nil {
		for _, place := range c.places {
			place.addTo(seen)
		}
	}
	return seen
}

// addTo adds the place. A link a call acts on counts as itself, not as what it
// leads to.
func (p *CallPlace) addTo(seen seenAt) {
	seen.add(p.Path, p.Info)
	seen.add(p.Folder, p.FolderInfo)
	if p.change != nil && p.change.entry != nil {
		seen.add(p.change.entry.path, p.change.entry.info)
		seen.add(p.change.entry.folder, p.change.entry.holds)
	}
}

func (b *ReadBoundary) seen() seenAt {
	seen := seenAt{}
	for _, place := range b.places() {
		if place.real != nil {
			seen.add(place.real.path, place.real.info)
			seen.add(place.real.folder, place.real.holds)
		}
		if place.entry != nil {
			seen.add(place.entry.path, place.entry.info)
			seen.add(place.entry.folder, place.entry.holds)
		}
	}
	return seen
}
