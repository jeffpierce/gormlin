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
//	project -> approvalPolicy on-request, sandbox workspace-write, cwd = conversation workspace
//	full    -> approvalPolicy never,      sandbox danger-full-access
//
// Plan and project ask on escalation so the adapter can answer by the same
// tier (native_approval.go); full never asks.
type threadPolicy struct {
	approval string
	sandbox  string
}

// threadPolicyFor refuses an unresolved tier and a project tier with no
// workspace (workspace-write needs the workspace as cwd to mean anything).
func threadPolicyFor(tier seam.ResolvedPermissionTier, workspaceRoot string) (threadPolicy, error) {
	switch tier.Tier {
	case seam.PermissionTierPlan:
		return threadPolicy{appserver.ApprovalOnRequest, appserver.SandboxReadOnly}, nil
	case seam.PermissionTierProject:
		if strings.TrimSpace(workspaceRoot) == "" {
			return threadPolicy{}, fmt.Errorf("codex: project tier needs the conversation workspace root, which is empty")
		}
		return threadPolicy{appserver.ApprovalOnRequest, appserver.SandboxWorkspaceWrite}, nil
	case seam.PermissionTierFull:
		return threadPolicy{appserver.ApprovalNever, appserver.SandboxDangerFull}, nil
	default:
		return threadPolicy{}, fmt.Errorf("codex: dispatch request has no valid permission tier (%q); refusing to start a thread", tier.Tier)
	}
}
