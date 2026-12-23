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

// FollowRuleLinks stores the folder each rule's path leads to now, for a rule
// that closes something and whose link was pointed elsewhere since: that
// folder then stays closed when the link is gone. While the link exists the
// rule holds there anyway. The revision stays: nobody changed a rule.
func (a *Authority) FollowRuleLinks() {
	security, _ := a.Security()
	if _, moved := followLinks(security.Permissions); !moved || a.homes == nil {
		return
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	security, _ = a.Security() // again, now that no other save can come between
	rules, _ := followLinks(security.Permissions)
	a.mu.Lock()
	a.config.Security.Permissions = rules
	next := a.snapshotLocked().Config
	a.mu.Unlock()
	_ = a.persistLocked(next) // it logs its failure; the rules in memory hold, and go with the next save
}

func followLinks(rules []seam.PermissionRule) ([]seam.PermissionRule, bool) {
	next, moved := rules, false
	for i, rule := range rules {
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		if !ok || rule.Level == seam.PermissionAlwaysAllow {
			continue
		}
		real, err := pathid.ResolveLenient(path)
		if err != nil || real == path || slices.Contains(rule.StoredPaths(), real) {
			continue
		}
		if !moved {
			next, moved = slices.Clone(rules), true
		}
		next[i].LaterPaths = append(slices.Clone(rule.LaterPaths), real)
	}
	return next, moved
}
