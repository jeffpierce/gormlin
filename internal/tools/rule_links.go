package tools

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// A rule can name a path that goes through a link. Without that link the rule
// leads nowhere, and what it protects is open. So a call that takes the link
// away, or puts something in its place, is decided about the link's own place
// and about what the rule protects as well (toolperm.HeldPath). Every rule at
// Deny or Ask holds its links this way, whatever action it names: without the
// link it is a rule about nothing. An Always allow opens nothing by it.

// ruleWay is a path that a rule at Deny or Ask names, and how it gets there.
type ruleWay struct {
	subject  string // of the rule
	rule     string // the path as the rule names it
	raw      string // rule, clean
	protects string // links followed
	links    []pathid.PassedLink
}

func (c *walkCall) ruleWays() []ruleWay {
	var ways []ruleWay
	for _, rule := range c.closing() {
		way := ruleWay{subject: rule.Subject, rule: rule.Path, raw: filepath.Clean(rule.Path), links: pathid.PassedLinks(rule.Path)}
		way.protects, _ = pathid.ResolveLenient(rule.Path)
		ways = append(ways, way)
	}
	return ways
}

// canTakeLinks reports a delete or a move while a closing rule goes through a
// link, or names the operator's project, where a worker's checkout can have one.
func (c *walkCall) canTakeLinks() bool {
	if c.action != "delete" && c.action != "move" {
		return false
	}
	return slices.ContainsFunc(c.closing(), func(rule toolperm.ClosingRule) bool {
		return c.checkout != "" && pathid.Within(filepath.Clean(rule.Path), c.operator(c.checkout)) || len(pathid.PassedLinks(rule.Path)) > 0
	})
}

// protectedThrough is what the rules protect by a path that goes through the
// link at path. info is of the link itself; nothing goes through another entry.
func (c *walkCall) protectedThrough(ways []ruleWay, path string, info fs.FileInfo) []toolperm.HeldPath {
	if info == nil || !leadsElsewhere(info) {
		return nil
	}
	at, infos := []string{path}, []fs.FileInfo{info}
	if seen := c.operator(path); seen != path { // the link the operator's own rules see there
		there, _ := os.Lstat(seen)
		at, infos = append(at, seen), append(infos, there)
	}
	var protected []toolperm.HeldPath
	for _, way := range ways {
		if way.protects == "" || slices.ContainsFunc(protected, func(held toolperm.HeldPath) bool {
			return held.Path == way.protects && held.Subject == way.subject
		}) {
			continue
		}
		if slices.ContainsFunc(at, func(link string) bool { return spelledIn(way.raw, link) }) ||
			slices.ContainsFunc(way.links, func(link pathid.PassedLink) bool {
				return slices.ContainsFunc(infos, func(info fs.FileInfo) bool { return info != nil && os.SameFile(info, link.Info) })
			}) {
			protected = append(protected, toolperm.HeldPath{Subject: way.subject, Rule: way.rule, Path: way.protects})
		}
	}
	return protected
}

// heldBy is what the rules protect by the link a call acts on, nil for a place
// that is no link.
func (c *walkCall) heldBy(place *decidedPlace) []toolperm.HeldPath {
	if c == nil || !place.actsOnLink() {
		return nil
	}
	return c.protectedThrough(c.ruleWays(), place.entry.path, place.entry.info)
}

// decidedHeld is heldBy for every path of a call whose places were recorded.
func decidedHeld(ctx context.Context, resource Resource, roots []string) []toolperm.HeldPath {
	call := walkCallFrom(ctx)
	if call == nil || resource.Kind != "path" {
		return nil
	}
	var held []toolperm.HeldPath
	for _, raw := range resource.paths() {
		held = append(held, call.heldBy(recordedPlace(ctx, raw, roots))...)
	}
	return held
}

// actsOnLink reports a call that was decided about a link itself.
func (p *decidedPlace) actsOnLink() bool {
	return p != nil && p.unfollowed && p.entry != nil && p.entry.info != nil && leadsElsewhere(p.entry.info)
}

// MayCopyLinked decides about what the link at path leads to, before a move to
// another file system makes a copy of it: the move was decided about the link.
// The copy reads it, so the rules on reading decide as well.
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
		if call.allows(call.evaluateBy(seen.covers, nil, []string{"path:" + place.real.path}, place.real.path)) {
			return ReadVerdict{}, true
		}
	}
	return ReadVerdict{Path: path, PathClass: ReadPathOutside, Rule: ReadRulePermission, Reason: quoted(path) + readRuledOutWords,
		Cause: "a move to another file system reads and copies what the link leads to, and the rules do not allow that"}, false
}
