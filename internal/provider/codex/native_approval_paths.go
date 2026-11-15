package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Use the host's canonical-path and protected-path authority, not a second
// native-only list. Full access bypasses this project-only gate at the caller.
func nativeWorkspaceWrite(workspace, path string) approvalVerdict {
	if workspace == "" || path == "" || !filepath.IsAbs(path) {
		return approvalVerdict{cause: "project tier requires an absolute file target and a conversation workspace"}
	}
	d := (tools.TierPolicy{}).Decide(context.Background(), tools.Origin{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		WorkspaceRoots: []string{workspace},
	}, "fs", "write", tools.Resource{Kind: "path", Primary: path})
	return approvalVerdict{grant: d.Allow, cause: d.Reason}
}

// Root grants authorize future descendant writes without another per-file
// decision. The current reply cannot encode the host's protected-path rules,
// including .git directories created later, so project cannot grant that scope.
func nativeWorkspaceGrant(workspace, path string) approvalVerdict {
	if v := nativeWorkspaceWrite(workspace, path); !v.grant {
		return v
	}
	return approvalVerdict{cause: "project tier cannot grant root-wide filesystem writes while protecting descendants; use per-file approvals or host file tools"}
}

// Legacy patch requests carry fileChanges, including update move_path targets.
// The newer approval can carry a grantRoot. Both feed the tier and custom-rule
// authorities so a rename cannot be authorized by its source alone.
func nativeFileApprovalPaths(p approvalParams) ([]string, error) {
	paths := make([]string, 0, len(p.Changes)+1)
	if p.GrantRoot != "" {
		paths = append(paths, p.GrantRoot)
	}
	for path, raw := range p.Changes {
		paths = append(paths, path)
		if err := appendNativeMovePaths(&paths, raw); err != nil {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func appendNativeMovePaths(paths *[]string, raw json.RawMessage) error {
	var change map[string]json.RawMessage
	if json.Unmarshal(raw, &change) != nil || change == nil {
		return fmt.Errorf("file change approval has an unreadable change")
	}
	for _, field := range []string{"move_path", "movePath"} {
		if target, ok := change[field]; ok && string(target) != "null" {
			var path string
			if json.Unmarshal(target, &path) != nil || path == "" {
				return fmt.Errorf("file change approval has an unreadable move target")
			}
			*paths = append(*paths, path)
		}
	}
	// Accept the externally tagged legacy update and the native kind wrapper.
	for _, field := range []string{"update", "Update", "kind"} {
		if nested, ok := change[field]; ok && len(nested) > 0 && nested[0] == '{' {
			if err := appendNativeMovePaths(paths, nested); err != nil {
				return err
			}
		}
	}
	return nil
}
