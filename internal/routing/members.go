package routing

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MemberRoute is one member of a pool or Auto choice with the facts its
// account route reports now. Route is the member qualified against the
// current configuration; Cause is set when the member is not admissible.
type MemberRoute struct {
	Route           seam.RouteModelIntent
	Listed          bool  // the route's model list names this model
	InputTokenLimit int64 // the listed input limit; 0 when the listing has none
	Cause           string
}

// Members returns the pool a choice names (the same list the chooser uses) and
// each member's route facts, from the listings the host holds: it answers the
// context meter, a page read, so it never waits for a provider. A member whose
// account route cannot be qualified is kept with its cause, never dropped
// silently.
func (p *Pools) Members(ctx context.Context, choice seam.RouteModelIntent) (Pool, []MemberRoute, error) {
	if p.capture != nil {
		bound, err := p.Bind(ctx)
		if err != nil {
			return Pool{}, nil, err
		}
		return bound.Members(ctx, choice)
	}
	pool, err := p.resolve(ctx, choice, p.auto.Read)
	if err != nil {
		return Pool{}, nil, err
	}
	if p.auto == nil || p.auto.inventory == nil {
		return Pool{}, nil, errors.New("route inventory unavailable")
	}
	type read struct {
		route AutoRoute
		err   error
	}
	reads := map[string]read{}
	out := make([]MemberRoute, 0, len(pool.Members))
	for _, member := range pool.Members {
		key := string(member.Route.RouteInstanceID) + "\x00" + string(member.Route.ExecutionMode)
		r, seen := reads[key]
		if !seen {
			r.route, r.err = p.auto.inventory.AutoRoute(ctx, member.Route)
			reads[key] = r
		}
		row := MemberRoute{Route: member.Route}
		switch {
		case r.err != nil:
			row.Cause = inventoryErrorMessage(r.err)
		default:
			qualified := r.route.Route
			qualified.PoolID, qualified.ExplicitUnverified = "", false
			qualified.VendorModelID, qualified.ObservationID = member.Route.VendorModelID, r.route.ObservationID
			row.Route = qualified
			for _, model := range r.route.Models {
				if model.ID == member.Route.VendorModelID {
					row.Listed = true
					if model.InputTokenLimit != nil {
						row.InputTokenLimit = *model.InputTokenLimit
					}
				}
			}
		}
		out = append(out, row)
	}
	return pool, out, nil
}
