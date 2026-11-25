package config

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrepareCurrentControlChange applies a user settings patch to the current
// durable snapshot. There is no caller revision to match: every patch applies
// to the live revision, so an unrelated change made since the caller's read
// never rejects the edit. BaseRevision on the result is that live revision;
// the host's prepared provider activation is pinned to it so its config and
// runtime snapshots publish together.
func (a *Authority) PrepareCurrentControlChange(ctx context.Context, cmd seam.ConfigApplyCommand) (*PreparedControlChange, error) {
	if a == nil || a.homes == nil {
		return nil, configError(seam.CodePolicyUnavailable, "homes_missing", "Durable configuration is unavailable.")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	current, err := a.activeSnapshot()
	if err != nil {
		return nil, err
	}
	return a.prepareControlSnapshot(cloneControlCommand(cmd), current)
}

// BaseRevision is the live revision this change was prepared against.
func (p *PreparedControlChange) BaseRevision() uint64 {
	if p == nil {
		return 0
	}
	return p.receipt.ObservedRevision
}
