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
