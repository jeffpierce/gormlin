package providerruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetRouteRecovery installs the host's lifetime-owned singleflight worker.
// The callback runs outside both runtime locks so it can publish a replacement.
func (r *Registry) SetRouteRecovery(recover func(context.Context, RouteUnavailable) error) {
	r.mu.Lock()
	r.recoverRoute = recover
	r.mu.Unlock()
}

// RouteChanges is raised each time the published set of unavailable routes is
// replaced: an activation published (a route became unavailable, recovered,
// or changed generation) or the runtime closed. Any number of replacements
// before it is read are one raise. Route recovery waits on it.
func (r *Registry) RouteChanges() <-chan struct{} { return r.routeWake }

// raiseRouteChangeLocked is called with r.mu held after activeUnavailable is
// replaced. It never blocks.
func (r *Registry) raiseRouteChangeLocked() {
	select {
	case r.routeWake <- struct{}{}:
	default:
	}
}

func (r *Registry) recoverUnavailable(ctx context.Context, route, account, routeType seam.OpaqueID) error {
	r.mu.Lock()
	row, unavailable := r.activeUnavailable[route]
	recover := r.recoverRoute
	closed := r.closed
	r.mu.Unlock()
	if closed || !unavailable || recover == nil || row.AccountID != account || row.RouteTypeID != routeType {
		return nil
	}
	// A failed attempt leaves the original route-local failure available below.
	// Cancellation belongs to this request; it does not cancel shared recovery.
	if err := recover(ctx, row); err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}
