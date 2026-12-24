package config

import (
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// storeRealFolders gives every rule about a path the real folder the path leads
// to, so that the rule still holds there when a link on the way is moved or
// deleted. A rule that was in before keeps the folders it had: its link may be
// gone by now. It reports whether a rule got one.
func storeRealFolders(rules, before []seam.PermissionRule) bool {
	was := map[string]seam.PermissionRule{}
	for _, rule := range before {
		was[SecurityRuleKey(rule)] = rule
	}
	stored := false
	for i := range rules {
		rule := &rules[i]
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		old := was[SecurityRuleKey(*rule)]
		if rule.LaterPaths = nil; rule.Level != seam.PermissionAlwaysAllow { // an Always allow opens no folder by itself
			rule.LaterPaths = old.LaterPaths
		}
		if rule.RealPath = old.RealPath; !ok || rule.RealPath != "" {
			continue
		}
		if real, err := pathid.ResolveLenient(path); err == nil && real != path {
			rule.RealPath, stored = real, true
		}
	}
	return stored
}

// keepFollowedFolders gives the rules of a snapshot prepared earlier the
// folders the same rules have in live by now: FollowRuleLinks stores them
// without a new revision, so nothing else shows that the snapshot lacks them.
// What the snapshot changed stands: a rule it dropped stays dropped, and one it
// made an Always allow opens no folder. The caller holds writeMu.
func keepFollowedFolders(rules, live []seam.PermissionRule) []seam.PermissionRule {
	now := map[string]seam.PermissionRule{}
	for _, rule := range live {
		now[SecurityRuleKey(rule)] = rule
	}
	next := slices.Clone(rules)
	for i := range next {
		rule := &next[i]
		if rule.Level == seam.PermissionAlwaysAllow {
			continue
		}
		for _, folder := range now[SecurityRuleKey(*rule)].StoredPaths() {
			if !slices.Contains(rule.StoredPaths(), folder) {
				rule.LaterPaths = append(slices.Clone(rule.LaterPaths), folder)
			}
		}
	}
	return next
}

// FollowRuleLinks stores the folder each rule's path leads to now, for a rule
// that closes something and whose link was pointed elsewhere since: that
// folder then stays closed when the link is gone. While the link exists the
// rule holds there anyway. The revision stays: nobody changed a rule.
//
// removed are the paths the call takes away. The error is why a folder could
// not be saved that a link among them, or in one of them, leads a rule to: a
// restart would lose it with the link. A failed save holds up no other call.
func (a *Authority) FollowRuleLinks(removed []string) error {
	security, _ := a.Security()
	if _, moved := followLinks(security.Permissions); a.homes == nil || len(moved) == 0 && !a.unsavedLinkIn(removed) {
		return nil
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	security, _ = a.Security() // again, now that no other save can come between
	rules, moved := followLinks(security.Permissions)
	a.mu.Lock()
	a.config.Security.Permissions = rules
	a.unsavedLinks = append(slices.Clone(a.unsavedLinks), moved...)
	next := a.snapshotLocked().Config
	a.mu.Unlock()
	needed := a.unsavedLinkIn(removed)
	if len(moved) == 0 && !needed {
		return nil // saved meanwhile
	}
	// It logs its failure; the rules in memory hold, and go with the next save.
	if err := a.persistLocked(next); err != nil && needed {
		return err
	}
	return nil
}

// followLinks also returns the keys of the rules that got a folder.
func followLinks(rules []seam.PermissionRule) (next []seam.PermissionRule, moved []string) {
	next = rules
	for i, rule := range rules {
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		if !ok || rule.Level == seam.PermissionAlwaysAllow {
			continue
		}
		real, err := pathid.ResolveLenient(path)
		if err != nil || real == path || slices.Contains(rule.StoredPaths(), real) {
			continue
		}
		if len(moved) == 0 {
			next = slices.Clone(rules)
		}
		next[i].LaterPaths = append(slices.Clone(rule.LaterPaths), real)
		moved = append(moved, SecurityRuleKey(rule))
	}
	return next, moved
}

// unsavedLinkIn reports whether a rule with a folder that is not saved yet goes
// through a link that is one of the paths, or lies in one.
func (a *Authority) unsavedLinkIn(paths []string) bool {
	a.mu.RLock()
	rules, unsaved := a.config.Security.Permissions, a.unsavedLinks
	a.mu.RUnlock()
	if len(paths) == 0 || len(unsaved) == 0 {
		return false
	}
	return slices.ContainsFunc(rules, func(rule seam.PermissionRule) bool {
		return slices.Contains(unsaved, SecurityRuleKey(rule)) &&
			slices.ContainsFunc(pathid.LinksOn(strings.TrimPrefix(rule.Scope, "path:")), func(link string) bool {
				return slices.ContainsFunc(paths, func(path string) bool { return pathid.HoldsEntry(path, link) })
			})
	})
}
