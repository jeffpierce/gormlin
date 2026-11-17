package bridge

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelDiscovery is supplied by normal-session composition, never by a page.
type ModelDiscovery interface {
	ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error)
	Read(context.Context, seam.BindingCoordinate) (modeldiscovery.Snapshot, error)
	Refresh(context.Context, uint64, seam.BindingCoordinate) (modeldiscovery.Observation, error)
}
