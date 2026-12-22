package palace

import (
	"context"
	"time"
)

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
	if base.LegacyBrowserHistoryCleared {
		s.log.Debug("legacy browser history already cleared", "module", "browser", "database", database, "effect", "saved visits kept")
		return nil
	}

	const cause = "legacy_secure_visits_share_history_with_ordinary_visits"
	c := s.shareLocked("legacy_browser_history", database, base)
	c.memories()
	c.edges()
	now := time.Now().UTC()
	writer := s.writerStamp(ctx, "ClearLegacyHistory")
	var deleted []citationStage
	for id, memory := range base.Memories {
		if memory == nil || memory.MemoryType != visitType {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := deleteMemoryCandidate(c.next, id); err != nil {
			return err
		}
		stage, _, err := s.stageCitationEdgesLocked(database, base, c.next, id, now, writer, nil)
		if err != nil {
			return err
		}
		deleted = append(deleted, stage)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.next.LegacyBrowserHistoryCleared = true
	if err := s.commitSnapshotCandidateLocked(database, c.next, "legacy_browser_history"); err != nil {
		return err
	}
	// One receipt covers the wipe: a visit no citation row touches has nothing to
	// settle, and settling it would write one INFO line per saved visit.
	s.cite.settled(now)
	for _, stage := range deleted {
		if _, pending := s.cite.pending[stage.plan.source]; !pending && stage.localRemoved == 0 && !s.citationCrossRowsFor(stage.plan) {
			continue
		}
		s.settleCitationEdgesLocked("", "delete", stage, writer, now)
	}
	s.log.Info("legacy browser history cleared", "module", "browser", "receipt", true,
		"database", database, "removed", len(deleted), "cause", cause)
	return nil
}
