package toolperm

import (
	"slices"
	"strings"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeniedPaths returns the places where the operator's rules deny this call, as
// Evaluate decides it, for a caller that cannot ask about each path: a command
// opens files without the permission authority seeing them. A place stays
// closed as a whole, also when a more exact rule allows something inside it.
func DeniedPaths(rules []seam.PermissionRule, subjects []string, agent string) []string {
	var out []string
	for _, rule := range rules {
		path, ok := strings.CutPrefix(rule.Scope, "path:")
		if !ok || strings.TrimSpace(path) == "" || rule.Level != seam.PermissionDeny {
			continue
		}
		for _, place := range append([]string{path}, rule.StoredPaths()...) {
			resolved, err := pathid.ResolveLenient(place)
			if err != nil || slices.Contains(out, resolved) {
				continue
			}
			best := bestRule(rules, Request{Subjects: subjects, Agent: agent, Scopes: []string{"path:" + resolved}})
			if best != nil && best.Level == seam.PermissionDeny {
				out = append(out, resolved)
			}
		}
	}
	return out
}
