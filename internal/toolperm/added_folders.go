package toolperm

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AddedFolder is a folder the operator named in a permission rule that lets a
// call through (Always allow or Ask first) for this subject and agent.
type AddedFolder struct {
	Path    string
	RuleKey string
}

// AddedFolders returns the path scopes of the operator's rules that match the
// call's subjects and agent and do not deny it. The Project tier reads only
// inside the conversation workspace plus these folders: a rule the operator
// wrote for a folder is how that folder is added. A deny rule adds nothing,
// and a rule scoped "*" names no folder. The permission authority still
// decides each call afterwards, so an Ask rule still asks. includeAsk false
// keeps only Always allow rules, for a reader that cannot raise an Ask.
func AddedFolders(rules []seam.PermissionRule, subjects []string, agent string, includeAsk bool) []AddedFolder {
	var out []AddedFolder
	for _, rule := range rules {
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		if !ok || strings.TrimSpace(path) == "" || rule.Level == seam.PermissionDeny {
			continue
		}
		if !includeAsk && rule.Level != seam.PermissionAlwaysAllow {
			continue
		}
		if subjectRank(rule.Subject, subjects) == 0 || !agentMatches(rule.Agent, agent) {
			continue
		}
		out = append(out, AddedFolder{Path: path, RuleKey: config.SecurityRuleKey(rule)})
		if rule.RealPath != "" {
			out = append(out, AddedFolder{Path: rule.RealPath, RuleKey: config.SecurityRuleKey(rule)})
		}
	}
	return out
}
