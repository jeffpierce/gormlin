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

// registerDurabilityDiagnostics publishes the ledger footprint, journal
// compaction and backups (storage) and the watched gormlin.json outcome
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
	out := map[string]any{"observed_at": time.Now().UTC(), "max_schema": ledger.MaxRegisteredVersion()}
	if space, err := l.Space(ctx); err != nil {
		out["ledger_error"] = err.Error()
	} else {
		out["ledger"] = space
	}
	if journal, err := store.ReadJournalFootprint(ctx); err != nil {
		out["journal_error"] = err.Error()
	} else {
		out["journal"] = journal
	}
	out["journal_compaction"] = journalCompaction.snapshot()
	replaced := ledger.ReplacedDir(l.Path())
	out["replaced_dir"] = replaced
	if files, bytes, err := ledger.FolderFootprint(replaced); err != nil {
		out["replaced_error"] = err.Error()
	} else {
		out["replaced_files"], out["replaced_bytes"] = files, bytes
	}
	dir := ledger.BackupDir(l.Path())
	out["backup_dir"] = dir
	entries, err := ledger.ListBackups(dir)
	if err != nil {
		out["backups_error"] = err.Error()
		return out
	}
	shown := make([]map[string]any, 0, storageBackupsShown)
	for i, entry := range entries {
		if i == storageBackupsShown {
			break
		}
		row := map[string]any{"name": entry.Name, "bytes": entry.Bytes, "taken_at": entry.TakenAt()}
		if entry.Manifest != nil {
			row["schema_version"], row["ledger_identity"] = entry.Manifest.SchemaVersion, entry.Manifest.LedgerIdentity
		} else {
			row["manifest_error"] = entry.ManifestErr
		}
		shown = append(shown, row)
	}
	out["backups"], out["backup_count"] = shown, len(entries)
	return out
}
