package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareCurrentControlChange applies a user settings patch to the current
// durable snapshot. A previously committed command still returns its exact
// receipt, but an ordinary change made since the UI last read settings does
// not turn into an operator-managed refresh/retry hold.
func (a *Authority) PrepareCurrentControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, seam.ConfigApplyCommand, error) {
	for attempt := 0; attempt < 4; attempt++ {
		prepared, err := a.PrepareControlChange(ctx, cmd)
		// Setup choices observe a proven conflict before rebasing so a later
		// operator/AI answer remains owned by its actual writer.
		if err != nil || prepared.Replayed() || prepared.Receipt().ErrorCode != seam.CodeConfigStale || setupChoicePatch(cmd.Patch) {
			return prepared, cmd, err
		}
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
