package providermodels

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
)

// ConfigReader and InventoryReader are the existing canonical authorities.
// Implementations are read-only here; this tool has no refresh port.
type ConfigReader interface {
	Read(context.Context) (config.Snapshot, error)
}

type InventoryReader interface {
	ReadRoute(context.Context, uint64, modeldiscovery.RouteCoordinate) (modeldiscovery.RouteSnapshot, error)
}

type Config struct {
	Lifetime  context.Context
	Store     *conversation.Store
	Providers ConfigReader
	Inventory InventoryReader
	Logger    *slog.Logger
}
