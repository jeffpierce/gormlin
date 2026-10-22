// Package requesttargets projects one exact account/route/model/payer target
// list for Admin and Alerts from retained model-discovery observations.
package requesttargets

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type InventoryReader interface {
	ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error)
}

type Authority struct {
	config    seam.ConfigControl
	topology  seam.ProviderAdminReader
	inventory InventoryReader
}

func New(config seam.ConfigControl, topology seam.ProviderAdminReader, inventory InventoryReader) *Authority {
	return &Authority{config: config, topology: topology, inventory: inventory}
}

func (a *Authority) ReadRequestTargets(ctx context.Context) (seam.RequestTargetsView, error) {
	if a == nil || a.config == nil {
		return seam.RequestTargetsView{}, fmt.Errorf("request targets: configuration reader unavailable")
	}
	view, err := a.config.ReadConfig(ctx)
	if err != nil {
		return seam.RequestTargetsView{}, err
	}
	return a.ResolveRequestTargets(ctx, view), nil
}

var _ seam.RequestTargetsReader = (*Authority)(nil)
var _ seam.RequestTargetsProjector = (*Authority)(nil)
