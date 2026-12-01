package palace

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const citationProjectionReadAttempts = 2

func (p *citationProjection) RebuildSet(ctx context.Context, views ViewSet) error {
	scope := views.Databases()
	current := views
	owned := false
	defer func() {
		if owned {
			current.Release()
		}
	}()
	started := time.Now()
	for attempt := 1; attempt <= citationProjectionReadAttempts; attempt++ {
		err := p.rebuildCitationSet(ctx, current)
		if err != citationRebuildRetry {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p.source == nil {
			return projectionUnavailable("The Palace citation projection source is unavailable.", CauseProjectionUnavailable)
		}
		if attempt == citationProjectionReadAttempts {
			p.diagnostic("info", "projection_rebuild", scope, current.Generations(), started, "refused", CauseProjectionStale,
				"attempt", attempt, "effect", "stopped_after_one_reread", "receipt", true)
			return citationInputsChangedError()
		}
		if owned {
			current.Release()
			owned = false
		}
		current, err = p.source.AcquireViews(ctx, scope)
		if err != nil {
			return err
		}
		owned = true
		p.diagnostic("info", "projection_rebuild", scope, current.Generations(), started, "retrying", "citation_inputs_changed",
			"attempt", attempt, "effect", "read_again_with_current_views", "receipt", true)
	}
	return citationInputsChangedError()
}

func citationInputsChangedError() error {
	return projectionError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction,
		"Palace citation inputs kept changing while the read was prepared. Retry the request.", CauseProjectionStale)
}
