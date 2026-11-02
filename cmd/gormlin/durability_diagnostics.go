package main

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// storageDiagnosticsTTL keeps the Admin diagnostics poll (every 2 s while
// open) from re-listing the homes' folders.
const storageDiagnosticsTTL = 15 * time.Second

// registerDurabilityDiagnostics publishes the data root and its homes
// (storage) and the watched gormlin.json outcome (config_file) as host
// diagnostics sections.
func registerDurabilityDiagnostics(service *diaghost.Service, l *homes.Homes, store *conversation.Store, authority *config.Authority) error {
	if service == nil {
		return nil
	}
	var mu sync.Mutex
	var cachedAt time.Time
	var cached *seam.HostStorageDiagnostics
	if err := service.RegisterStorage(func(ctx context.Context) (seam.HostStorageDiagnostics, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != nil && time.Since(cachedAt) < storageDiagnosticsTTL {
			return *cached, nil
		}
		cached, cachedAt = readStorageDiagnostics(ctx, l, store, authority.Current().Config.MemoryDatabaseDirectory), time.Now()
		return *cached, nil
	}); err != nil {
		return err
	}
	return service.RegisterConfigFile(func(context.Context) (seam.HostConfigFileDiagnostics, error) {
		return configFileObservations.Current(), nil
	})
}
