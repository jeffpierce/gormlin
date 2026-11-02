package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareCurrentControlChange applies a user settings patch to the current
// durable snapshot: the command is prepared against the live revision, not the
// revision the UI last read, so an unrelated change made since then never
// rejects the operator's edit. Setup choices keep their submitted revision so a
// conflicting answer from another writer is reported rather than overwritten.
func (a *Authority) PrepareCurrentControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, seam.ConfigApplyCommand, error) {
	if !setupChoicePatch(cmd.Patch) {
		current, err := a.Read(ctx)
		if err != nil {
			return nil, cmd, err
		}
		cmd.ExpectedRevision = current.Revision
	}
	prepared, err := a.PrepareControlChange(ctx, cmd)
	return prepared, cmd, err
}

func setupChoicePatch(patch seam.ConfigPatch) bool {
	return patch.General != nil && (patch.General.Onboarding != nil || patch.General.PageAccessibilityPolicy != nil)
}
