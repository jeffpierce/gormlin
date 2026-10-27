package main

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// storageDiagnosticsTTL keeps the Admin diagnostics poll (every 2 s while
// open) from re-counting the journal and re-reading the backup folder.
const storageDiagnosticsTTL = 15 * time.Second

const storageBackupsShown = 5

// registerDurabilityDiagnostics publishes the journal footprint and
// compaction (storage) and the watched gormlin.json outcome
// (config_file) as host diagnostics sections.
func registerDurabilityDiagnostics(service *diaghost.Service, l *ledger.Ledger, store *conversation.Store) error {
	if service == nil {
		return nil
	}
	var mu sync.Mutex
	var cachedAt time.Time
	var cached map[string]any
	if err := service.RegisterSection(seam.DiagnosticsStorage, func(ctx context.Context) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != nil && time.Since(cachedAt) < storageDiagnosticsTTL {
			return cached, nil
		}
		cached, cachedAt = readStorageDiagnostics(ctx, l, store), time.Now()
		return cached, nil
	}); err != nil {
		return err
	}
	return service.RegisterSection(seam.DiagnosticsConfigFile, func(context.Context) (any, error) {
		return configFileObservations.Current(), nil
	})
}

// readStorageDiagnostics reports each part independently: one unreadable
// part is named in place and never hides the others.
func readStorageDiagnostics(ctx context.Context, l *ledger.Ledger, store *conversation.Store) map[string]any {
	out := map[string]any{"observed_at": time.Now().UTC()}
	if journal, err := store.ReadJournalFootprint(ctx); err != nil {
		out["journal_error"] = err.Error()
	} else {
		out["journal"] = journal
	}
	out["journal_compaction"] = journalCompaction.snapshot()
	return out
}
