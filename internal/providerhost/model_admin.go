package providerhost

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelAdmin freezes a narrow operator intent before handing the full graph to
// the existing activation owner. Its gate is context-aware; activation retains
// the process-wide publication/CAS boundary shared with other mutations.
type ModelAdmin struct {
	db        *homes.Homes
	config    *config.Authority
	resources *Resources
	log       *slog.Logger
	gate      chan struct{}
}

func NewModelAdmin(db *homes.Homes, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderModelAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &ModelAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1)}
}
