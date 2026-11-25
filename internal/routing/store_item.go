package routing

import "github.com/jeffpierce/gormlin/internal/seam"

// poolMissing is an edit of a pool that no longer exists (gormlin:189: per-item
// edits name their item; a gone item is a plain not-found, never a revision
// refusal).
func poolMissing() error {
	return seam.TypedError{Code: seam.CodeConfigItemMissing, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "That route pool no longer exists; it may have been deleted. Save it as a new pool to keep it.",
		UnderlyingCause: seam.UnderlyingCause{Source: "routing", Type: "pool_missing"}}
}

// logPoolItem is the per-item receipt line shared with MCP servers and
// schedules. Pools are edited under the store mutex against the saved
// section, which has no revision, so the line carries none.
func (s *Store) logPoolItem(op seam.ConfigItemOp, id, outcome string, extra ...any) {
	fields := append([]any{"receipt", true, "kind", string(seam.ConfigItemRoutePool), "op", string(op), "item_id", id, "outcome", outcome}, extra...)
	s.log.Info("configuration item patched", fields...)
}
