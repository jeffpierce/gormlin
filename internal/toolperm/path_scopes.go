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
	var out []string
	add := func(scope string) { out = addPath(out, scope) }
	for _, rule := range a.agentRules(g, req) {
		if subjectRank(rule.Subject, req.Subjects) != 0 {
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

// agentRules are the rules for the call's agent or for the operator's.
func (a *Authority) agentRules(g *seam.OperatorGrantSnapshot, req Request) []seam.PermissionRule {
	security, _ := a.security()
	rules := security.Permissions
	if g != nil {
		rules = append(slices.Clone(rules), g.SecurityRules...)
	}
	return slices.DeleteFunc(slices.Clone(rules), func(rule seam.PermissionRule) bool {
		return !agentMatches(rule.Agent, req.Agent) && (g == nil || !agentMatches(rule.Agent, string(g.StandingAgentID)))
	})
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
