package toolperm

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PathScopes returns the paths named by every rule and conversation grant that
// can decide this call by its path. Between two of them the decision cannot
// change but at the root of a worker's checkout (OperatorCheckout), so a walk
// asks Evaluate only where it meets one of these. They decide nothing themselves. g is the operator's grant the call runs on, or nil.
func (a *Authority) PathScopes(g *seam.OperatorGrantSnapshot, req Request) []string {
	out := a.rulePaths(g, req, func(seam.PermissionRule) bool { return true })
	add := func(scope string) { out = addPath(out, scope) }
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

// ClosingPaths are the paths of PathScopes that a rule at Deny or Ask names: the
// ones the operator wants to keep a call away from.
func (a *Authority) ClosingPaths(g *seam.OperatorGrantSnapshot, req Request) []string {
	return a.rulePaths(g, req, func(rule seam.PermissionRule) bool { return rule.Level != seam.PermissionAlwaysAllow })
}

// rulePaths are the paths of the rules that can decide this call, for its agent
// or for the operator's.
func (a *Authority) rulePaths(g *seam.OperatorGrantSnapshot, req Request, wanted func(seam.PermissionRule) bool) []string {
	var out []string
	security, _ := a.security()
	rules := security.Permissions
	if g != nil {
		rules = append(slices.Clone(rules), g.SecurityRules...)
	}
	for _, rule := range rules {
		if subjectRank(rule.Subject, req.Subjects) != 0 && wanted(rule) &&
			(agentMatches(rule.Agent, req.Agent) || g != nil && agentMatches(rule.Agent, string(g.StandingAgentID))) {
			out = addPath(out, rule.Scope)
		}
	}
	return out
}

func addPath(paths []string, scope string) []string {
	if path, ok := strings.CutPrefix(scope, "path:"); ok && strings.TrimSpace(path) != "" && !slices.Contains(paths, path) {
		return append(paths, path)
	}
	return paths
}

// OperatorCheckout is the root of the worker's checkout that OperatorPath takes
// for the operator's project, empty when there is none.
func OperatorCheckout(g *seam.OperatorGrantSnapshot) string {
	if g == nil || g.WorkspaceRoot == "" {
		return ""
	}
	return g.ExecutionWorkspaceRoot
}

// OperatorPath is path as the operator's own rules see it: a worker's
// dedicated checkout is judged as the operator's project folder.
func OperatorPath(g *seam.OperatorGrantSnapshot, path string) string {
	checkout := OperatorCheckout(g)
	if checkout == "" {
		return path
	}
	rel, err := filepath.Rel(checkout, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.Join(g.WorkspaceRoot, rel)
}
