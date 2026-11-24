package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareCurrentControlChange applies a user settings patch to the current
// durable snapshot: the command is prepared against the live revision, not the
// revision the UI last read, so an unrelated change made since then never
// rejects the operator's edit. The live revision also pins the host's prepared
// provider activation so its config and runtime snapshots publish together.
func (a *Authority) PrepareCurrentControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, seam.ConfigApplyCommand, error) {
	if a == nil || a.homes == nil {
		return nil, cmd, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if err := ctx.Err(); err != nil {
		return nil, cmd, err
	}
	current, err := a.activeSnapshot()
	if err != nil {
		return nil, cmd, err
	}
	cmd.ExpectedRevision = current.Revision
	prepared, err := a.prepareControlSnapshot(cloneControlCommand(cmd), current)
	return prepared, cmd, err
}
