package tools

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A rule can name a path that goes through a link. Without that link the rule
// leads nowhere, and what it protects is open. So a call that takes the link
// away, or puts something in its place, is decided about the link's own place
// and about what the rule protects as well. Only a rule at Deny or Ask holds a
// link this way: both places have to be allowed, so an Always allow opens
// nothing by it.

// ruleWay is a path that a rule at Deny or Ask names, and how it gets there.
type ruleWay struct {
	raw      string // as the rule names it
	protects string // links followed
	links    []pathid.PassedLink
}

func (c *walkCall) ruleWays() []ruleWay {
	var ways []ruleWay
	for _, raw := range c.closing() {
		way := ruleWay{raw: filepath.Clean(raw), links: pathid.PassedLinks(raw)}
		way.protects, _ = pathid.ResolveLenient(raw)
		ways = append(ways, way)
	}
	return ways
}

// protectedThrough is what the rules protect by a path that goes through the
// link at path. info is of the link itself; nothing goes through another entry.
func (c *walkCall) protectedThrough(ways []ruleWay, path string, info fs.FileInfo) []string {
	if info == nil || !leadsElsewhere(info) {
		return nil
	}
	at, infos := []string{path}, []fs.FileInfo{info}
	if seen := c.operator(path); seen != path { // the link the operator's own rules see there
		there, _ := os.Lstat(seen)
		at, infos = append(at, seen), append(infos, there)
	}
	var protected []string
	for _, way := range ways {
		if way.protects == "" || slices.Contains(protected, way.protects) {
			continue
		}
		if slices.ContainsFunc(at, func(link string) bool { return spelledIn(way.raw, link) }) ||
			slices.ContainsFunc(way.links, func(link pathid.PassedLink) bool {
				return slices.ContainsFunc(infos, func(info fs.FileInfo) bool { return info != nil && os.SameFile(info, link.Info) })
			}) {
			protected = append(protected, way.protects)
		}
	}
	return protected
}

// linkScopes are the paths the rules are matched with for a call that acts on
// the link at entry: its own place, not where it leads.
func (c *walkCall) linkScopes(entry *decidedSpot) []string {
	if c == nil {
		return []string{entry.path}
	}
	return append([]string{entry.path}, c.protectedThrough(c.ruleWays(), entry.path, entry.info)...)
}

// actsOnLink reports a call that was decided about a link itself.
func (p *decidedPlace) actsOnLink() bool {
	return p != nil && p.unfollowed && p.entry != nil && p.entry.info != nil && leadsElsewhere(p.entry.info)
}

// MayCopyLinked decides about what the link at path leads to, before a move to
// another file system makes a copy of it: the move was decided about the link.
func MayCopyLinked(ctx context.Context, path string) (ReadVerdict, bool) {
	if !HasPathRules(ctx) {
		return ReadVerdict{}, true
	}
	call, place := walkCallFrom(ctx), (*decidedPlace)(nil)
	if boundary := ReadBoundaryFrom(ctx); boundary != nil {
		place = boundary.placeOf(filepath.Clean(path))
	} else {
		place = call.changePlace(filepath.Clean(path)).change
	}
	if place != nil && place.real != nil {
		seen := seenAt{}
		seen.add(place.real.path, place.real.info)
		seen.add(place.real.folder, place.real.holds)
		if call.allows(call.evaluateBy(seen.covers, place.real.path)) {
			return ReadVerdict{}, true
		}
	}
	return ReadVerdict{Path: path, PathClass: ReadPathOutside, Rule: ReadRulePermission, Reason: quoted(path) + readRuledOutWords,
		Cause: "a move to another file system copies what the link leads to, and the rules do not allow that"}, false
}
