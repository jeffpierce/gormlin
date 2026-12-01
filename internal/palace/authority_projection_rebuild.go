package palace

import "context"

// Rebuild reads view whole and publishes authority state stamped with that
// View's Generation. It is deterministic: every projection inside it sorts by
// the shared total claim key built from stored data alone, so two rebuilds over
// one Generation produce identical state. It writes nothing, persists nothing,
// and calls no other projection's Rebuild.
func (p *AuthorityProjection) Rebuild(ctx context.Context, view View) error {
	if view == nil {
		_, err := p.rebuildHeld(ctx, view, nil)
		return err
	}
	const attempts = 3
	database := view.Database()
	current := view
	owned := false
	defer func() {
		if owned {
			current.Release()
		}
	}()
	for attempt := 1; attempt <= attempts; attempt++ {
		published, err := p.rebuildHeld(ctx, current, nil)
		if err != nil && errorCause(err) != CauseProjectionStale {
			return err
		}
		if err == nil && published {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt == attempts || p.source == nil {
			p.log.Info("palace authority projection re-read", "module", "palace",
				"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
				"attempt", attempt, "of", attempts, "cause", CauseProjectionStale,
				"effect", "latest held view retained without publishing", "receipt", true)
			return nil
		}
		if owned {
			current.Release()
			owned = false
		}
		current, err = p.source.AcquireView(ctx, database)
		if err != nil {
			return err
		}
		owned = true
		p.log.Info("palace authority projection re-read", "module", "palace",
			"op", "projection_rebuild", "projection", authorityProjectionName, "db", database,
			"attempt", attempt, "of", attempts, "cause", CauseProjectionStale,
			"effect", "read_again_with_current_view", "receipt", true)
	}
	return nil
}
