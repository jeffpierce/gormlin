package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
)

// SpaceReport is the ledger's on-disk footprint as SQLite and the file
// system see it. Free pages are space a VACUUM would return to the disk.
type SpaceReport struct {
	Path          string `json:"path"`
	FileBytes     int64  `json:"file_bytes"`
	WALBytes      int64  `json:"wal_bytes"`
	PageSize      int64  `json:"page_size"`
	PageCount     int64  `json:"page_count"`
	FreePages     int64  `json:"free_pages"`
	FreeBytes     int64  `json:"free_bytes"`
	SchemaVersion int64  `json:"schema_version"`
}

// Space reads the footprint. Once the pools exist it reads through a reader
// connection, so a diagnostics poll never queues behind the single writer.
func (l *Ledger) Space(ctx context.Context) (SpaceReport, error) {
	var report SpaceReport
	if l == nil || l.db == nil {
		return report, errors.New("ledger: space on nil ledger")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	report.Path = l.path
	db := l.db
	if value, ok := poolRegistry.Load(l); ok && value.(*ledgerPools).readers != nil {
		db = value.(*ledgerPools).readers
	}
	for _, item := range []struct {
		name string
		into *int64
	}{{"page_size", &report.PageSize}, {"page_count", &report.PageCount}, {"freelist_count", &report.FreePages}, {"user_version", &report.SchemaVersion}} {
		if err := db.QueryRowContext(ctx, "PRAGMA "+item.name).Scan(item.into); err != nil {
			return report, fmt.Errorf("ledger: read %s: %w", item.name, err)
		}
	}
	report.FreeBytes = report.FreePages * report.PageSize
	if info, err := os.Stat(l.path); err == nil {
		report.FileBytes = info.Size()
	}
	if info, err := os.Stat(l.path + "-wal"); err == nil {
		report.WALBytes = info.Size()
	}
	return report, nil
}

// ReclaimThreshold decides when free pages are worth a VACUUM: both an
// absolute floor and a share of the file, so a small ledger is never
// rewritten for a few pages and a large one is not rewritten for a sliver.
type ReclaimThreshold struct {
	MinFreeBytes int64
	MinFreeShare float64
}

// Worth reports whether the report crosses the threshold.
func (t ReclaimThreshold) Worth(report SpaceReport) bool {
	if report.PageCount <= 0 || report.FreeBytes < t.MinFreeBytes {
		return false
	}
	return float64(report.FreePages)/float64(report.PageCount) >= t.MinFreeShare
}

// Reclaim runs VACUUM when the free space crosses the threshold. It must run
// while nothing else uses the ledger (boot, before domain traffic): VACUUM
// holds the writer for its whole duration. A failed VACUUM changes nothing.
func (l *Ledger) Reclaim(ctx context.Context, threshold ReclaimThreshold, log *slog.Logger) (before, after SpaceReport, ran bool, err error) {
	if log == nil {
		log = slog.Default()
	}
	before, err = l.Space(ctx)
	if err != nil {
		return before, before, false, err
	}
	if !threshold.Worth(before) {
		log.Debug("ledger reclaim skipped", "module", "ledger", "file_bytes", before.FileBytes,
			"free_bytes", before.FreeBytes, "free_pages", before.FreePages, "page_count", before.PageCount)
		return before, before, false, nil
	}
	log.Info("ledger reclaim started", "module", "ledger", "receipt", true, "file_bytes", before.FileBytes,
		"free_bytes", before.FreeBytes, "free_pages", before.FreePages, "page_count", before.PageCount)
	started := time.Now()
	if _, err = l.db.ExecContext(ctx, "VACUUM"); err != nil {
		return before, before, false, fmt.Errorf("ledger: vacuum: %w", err)
	}
	if _, err = l.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		log.Warn("ledger reclaim checkpoint failed", "module", "ledger", "cause", err.Error())
	}
	after, err = l.Space(ctx)
	if err != nil {
		return before, after, true, err
	}
	log.Info("ledger reclaim receipt", "module", "ledger", "receipt", true,
		"before_bytes", before.FileBytes, "after_bytes", after.FileBytes, "returned_bytes", before.FileBytes-after.FileBytes,
		"free_pages_before", before.FreePages, "free_pages_after", after.FreePages,
		"duration_ms", time.Since(started).Milliseconds())
	return before, after, true, nil
}
