package palace

import (
	"context"
	"maps"
	"time"
)

// legacyHistoryWipeKey is the InstructionSnapshots row that says the one-time
// wipe is complete. It is a row and not a new snapshot field because a build
// that does not know a field drops it on its next save, and the wipe would run
// again after a rollback and a second upgrade. Older builds, 33237eb8
// included, load this map and save it back unchanged. Nothing lists, searches,
// counts or deletes its rows, so the marker is never a visit and Clear history
// cannot remove it. The key is durable: never rename it.
const legacyHistoryWipeKey = "gormlin.browser.legacy-history-wipe.v1"

// ClearLegacyHistory removes the visit rows already present at first Browser
// startup with the cleanup. The completion marker and deletions share one
// checkpoint so a restart cannot run the cleanup against newly saved visits.
func (s *Store) ClearLegacyHistory(ctx context.Context, database, visitType string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	base, err := s.readExistingEngineLocked(database)
	if err != nil {
		return err
	}
	if marker, done := base.InstructionSnapshots[legacyHistoryWipeKey]; done {
		s.log.Debug("legacy browser history already cleared", "module", "browser", "database", database,
			"cleared_at", marker.SourceUpdatedAt, "marker", legacyHistoryWipeKey, "effect", "saved visits kept")
		return nil
	}

	const cause = "legacy_secure_visits_share_history_with_ordinary_visits"
	c := s.shareLocked("legacy_browser_history", database, base)
	now := time.Now().UTC()
	writer := s.writerStamp(ctx, "ClearLegacyHistory")
	deleted, err := s.stageDeleteTypeLocked(ctx, c, visitType, writer, now)
	if err != nil {
		return err
	}
	// InstructionSnapshots is not an engineCOW map, so it is copied here.
	c.next.InstructionSnapshots = maps.Clone(c.next.InstructionSnapshots)
	c.next.InstructionSnapshots[legacyHistoryWipeKey] = instructionSnapshot{Database: database,
		SourceUpdatedAt: now.Format(time.RFC3339Nano), Subject: "legacy browser history cleared", Content: cause,
		Digest: legacyHistoryWipeKey}
	if err := s.commitSnapshotCandidateLocked(database, c.next, "legacy_browser_history"); err != nil {
		return err
	}
	s.settleDeletedLocked(deleted, writer, now)
	s.log.Info("legacy browser history cleared", "module", "browser", "receipt", true,
		"database", database, "removed", len(deleted), "cause", cause)
	return nil
}
