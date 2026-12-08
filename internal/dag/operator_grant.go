package dag

import (
	"context"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) freezeRunOperatorGrant(ctx context.Context, cmd seam.DAGCreateCommand, parent seam.ConversationCoordinate, ws *seam.DAGRunWorkspace, snap config.Snapshot) (*seam.OperatorGrantSnapshot, error) {
	if cmd.Agent != nil {
		return cmd.OperatorGrant.Clone(), nil
	}
	if s.captureOperatorGrant == nil {
		return nil, nil
	}
	tier, err := seam.ResolveConfiguredPermissionTier(config.GeneralSettingsForSnapshot(snap.Config), parent.ConversationID, parent.StandingAgentID, seam.ConfigRevisionInt(int64(snap.Revision)))
	if err != nil {
		return nil, err
	}
	root := ""
	if ws != nil && ws.Selection.Path != "" {
		root, err = filepath.EvalSymlinks(ws.Selection.Path)
		if err != nil {
			return nil, err
		}
	}
	return s.captureOperatorGrant(ctx, seam.OperatorGrantSnapshot{PrincipalID: cmd.Endpoint.PrincipalID, ConversationID: parent.ConversationID,
		StandingAgentID: parent.StandingAgentID, PermissionTier: tier, PermissionCeiling: tier.Tier, WorkspaceRoot: root})
}

// Only worktrees the DAG owner provisioned may replace a worker's effective
// workspace. Keep the original operator coordinate for subsequent revocation.
func taskOperatorGrant(run *runDoc, wt *worktreeDoc) (*seam.OperatorGrantSnapshot, error) {
	out := run.OperatorGrant.Clone()
	if out == nil || wt == nil {
		return out, nil
	}
	path, err := filepath.EvalSymlinks(wt.Path)
	if err != nil {
		return nil, err
	}
	out.ExecutionWorkspaceRoot = path
	return out, nil
}
