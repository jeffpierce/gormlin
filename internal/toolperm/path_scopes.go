package toolperm

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PathScopes returns the paths named by every rule and conversation grant that
// can decide this call by its path. Between two of them the decision cannot
// change, so a walk asks Evaluate only where it meets one. They decide
// nothing themselves. g is the operator's grant the call runs on, or nil.
func (a *Authority) PathScopes(g *seam.OperatorGrantSnapshot, req Request) []string {
	var out []string
	add := func(scope string) {
		if path, ok := strings.CutPrefix(scope, "path:"); ok && strings.TrimSpace(path) != "" && !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	security, _ := a.security()
	rules := security.Permissions
	if g != nil {
		rules = append(slices.Clone(rules), g.SecurityRules...)
	}
	for _, rule := range rules {
		if subjectRank(rule.Subject, req.Subjects) != 0 &&
			(agentMatches(rule.Agent, req.Agent) || g != nil && agentMatches(rule.Agent, string(g.StandingAgentID))) {
			add(rule.Scope)
		}
	}
	if g != nil {
		for _, saved := range g.ConversationGrants {
			add(saved.Scope)
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, grant := range a.grants {
		if grant.ConversationID == req.ConversationID || g != nil && grant.ConversationID == string(g.ConversationID) {
			add(grant.Scope)
		}
	}
	return out
}

// OperatorPath is path as the operator's own rules see it: a worker's
// dedicated checkout is judged as the operator's project folder.
func OperatorPath(g *seam.OperatorGrantSnapshot, path string) string {
	if g == nil || g.ExecutionWorkspaceRoot == "" || g.WorkspaceRoot == "" {
		return path
	}
	rel, err := filepath.Rel(g.ExecutionWorkspaceRoot, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.Join(g.WorkspaceRoot, rel)
}
