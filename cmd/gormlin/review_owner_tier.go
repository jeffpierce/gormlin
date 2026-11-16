package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runOwnerTier reads the access level a run's owner resolves to now: the
// conversation that started the run, with its standing agent, resolved from
// the live configuration by the rule its turns and its composer use.
func runOwnerTier(runs *dag.Store, authority *config.Authority) review.RunOwnerTier {
	return func(ctx context.Context, run seam.OpaqueID) (seam.ResolvedPermissionTier, error) {
		info, err := runs.ReadRunArtifactInfo(ctx, run)
		if err != nil {
			return seam.ResolvedPermissionTier{}, err
		}
		snapshot := authority.Current()
		return seam.ResolveConfiguredPermissionTier(config.GeneralSettingsForSnapshot(snapshot.Config),
			info.Parent.ConversationID, info.Parent.StandingAgentID, seam.ConfigRevisionInt(int64(snapshot.Revision)))
	}
}
