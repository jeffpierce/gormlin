package tools

import (
	"context"
	"path/filepath"
)

// actsOnLink reports a call that was decided about a link itself.
func (p *decidedPlace) actsOnLink() bool {
	return p != nil && p.unfollowed && p.entry != nil && p.entry.info != nil && leadsElsewhere(p.entry.info)
}

// MayCopyLinked decides about what the link at path leads to, before a move to
// another file system makes a copy of it: the move was decided about the link.
// The copy reads it, so the rules on reading decide.
func MayCopyLinked(ctx context.Context, path string) (ReadVerdict, bool) {
	call, place := walkCallFrom(ctx), (*decidedPlace)(nil)
	if boundary := ReadBoundaryFrom(ctx); boundary != nil {
		if place = boundary.placeOf(filepath.Clean(path)); place != nil && !place.target.Allowed {
			return place.target, false // the project does not have it
		}
	}
	if call == nil {
		return ReadVerdict{}, true
	}
	if ReadBoundaryFrom(ctx) == nil {
		place = call.changePlace(filepath.Clean(path)).change
	}
	if place != nil && place.real != nil {
		seen := seenAt{}
		seen.add(place.real.path, place.real.info)
		seen.add(place.real.folder, place.real.holds)
		if call.allows(call.evaluateBy(seen.covers, []string{"path:" + place.real.path})) {
			return ReadVerdict{}, true
		}
	}
	return ReadVerdict{Path: path, PathClass: ReadPathOutside, Rule: ReadRulePermission, Reason: quoted(path) + readRuledOutWords,
		Cause: "a move to another file system reads and copies what the link leads to, and the rules do not allow that"}, false
}
