package config

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// storeRealFolders gives every rule about a path the real folder the path leads
// to, so that the rule still holds there when a link on the way is moved or
// deleted. A rule that was in before keeps the folder it had: its link may be
// gone by now. It reports whether a rule got one.
func storeRealFolders(rules, before []seam.PermissionRule) bool {
	was := map[string]string{}
	for _, rule := range before {
		was[SecurityRuleKey(rule)] = rule.RealPath
	}
	stored := false
	for i := range rules {
		rule := &rules[i]
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		if rule.RealPath = was[SecurityRuleKey(*rule)]; !ok || rule.RealPath != "" {
			continue
		}
		if real, err := pathid.ResolveLenient(path); err == nil && real != path {
			rule.RealPath, stored = real, true
		}
	}
	return stored
}
