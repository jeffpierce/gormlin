package codex

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// threadPolicy is the Codex thread/start (and thread/resume) policy fields for
// one conversation tier. Mapping table:
//
//	plan    -> approvalPolicy on-request, sandbox read-only
//	project -> approvalPolicy never, named permission profile (project_read_boundary.go)
//	full    -> approvalPolicy never,      sandbox danger-full-access
//
// Plan can ask on escalation; Project stays inside the active profile.
type threadPolicy struct {
	approval string
	sandbox  string
}

// threadPolicyFor refuses an unresolved tier and a project tier with no
// workspace (the named profile needs its exact workspace root).
func threadPolicyFor(tier seam.ResolvedPermissionTier, workspaceRoot string) (threadPolicy, error) {
	switch tier.Tier {
	case seam.PermissionTierPlan:
		return threadPolicy{appserver.ApprovalOnRequest, appserver.SandboxReadOnly}, nil
	case seam.PermissionTierProject:
		if strings.TrimSpace(workspaceRoot) == "" {
			return threadPolicy{}, fmt.Errorf("codex: project tier needs the conversation workspace root, which is empty")
		}
		return threadPolicy{appserver.ApprovalNever, ""}, nil
	case seam.PermissionTierFull:
		return threadPolicy{appserver.ApprovalNever, appserver.SandboxDangerFull}, nil
	default:
		return threadPolicy{}, fmt.Errorf("codex: dispatch request has no valid permission tier (%q); refusing to start a thread", tier.Tier)
	}
}
