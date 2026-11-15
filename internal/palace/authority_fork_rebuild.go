package palace

import "context"

func (p *AuthorityProjection) rebuildHeld(ctx context.Context, view View, consume func(*authorityBuilt) error) (bool, error) {
	return p.rebuildHeldWithinLimits(ctx, view, consume, ProjectionMaxEntries, ProjectionMaxRetainedBytes)
}

func (p *AuthorityProjection) noteForkFailure(ctx context.Context, database string, generation Generation, err error) {
	cause := errorCause(err)
	if ctx.Err() != nil {
		cause = "cancelled"
	}
	if cause == "" {
		cause = "projection_unavailable"
	}
	p.log.Warn("palace authority fork projection unavailable", "module", "palace", "op", "projection_rebuild", "db", database,
		"gen_seq", generation.Sequence, "cause", cause, "effect", "no partial fork findings published")
}
