package routing

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RefError is why a pool reference cannot be used for a send; Cause is the
// typed cause and Message the operator sentence.
type RefError struct{ Cause, Message string }

func (e *RefError) Error() string { return e.Cause + ": " + e.Message }

// Pools is the one route-pool authority: the saved pools (Store) and Auto,
// which the host builds from the chosen account route's models.
type Pools struct {
	*Store
	auto *AutoSource
}

func NewPools(store *Store, auto *AutoSource) *Pools { return &Pools{Store: store, auto: auto} }

// Auto reads Auto for one account route (the Chat menu's Auto row).
func (p *Pools) Auto(ctx context.Context, choice seam.RouteModelIntent) (AutoView, error) {
	return p.auto.Read(ctx, choice), nil
}

// Resolve returns the pool a choice names at send: Auto built from its account
// route, or the saved pool by ID. An unusable reference is a *RefError.
func (p *Pools) Resolve(ctx context.Context, choice seam.RouteModelIntent) (Pool, error) {
	if choice.IsAutoPool() {
		view := p.auto.Read(ctx, choice)
		if len(view.Pool.Members) == 0 {
			return Pool{}, &RefError{Cause: view.Cause, Message: view.Unavailable}
		}
		return view.Pool, nil
	}
	pool, found, err := p.Get(ctx, choice.PoolID)
	switch {
	case err != nil:
		return Pool{}, &RefError{Cause: "route_pool_unreadable", Message: "The route pool could not be read."}
	case !found:
		return Pool{}, &RefError{Cause: "route_pool_missing", Message: "The selected route pool no longer exists. Pick a model or another pool."}
	}
	return pool, nil
}
