package palace

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DeleteType deletes every memory of memoryType in database with one write and
// returns how many went. If that write fails, none are deleted. Memories of
// other types stay.
func (s *Store) DeleteType(ctx context.Context, database, memoryType string) (int, error) {
	writer := s.writerStamp(ctx, "DeleteType")
	s.mu.Lock()
	defer s.mu.Unlock()
	base, err := s.readExistingEngineLocked(database)
	if err != nil {
		return 0, err
	}
	c := s.shareLocked("memory_delete", database, base)
	now := time.Now().UTC()
	deleted, err := s.stageDeleteTypeLocked(ctx, c, memoryType, writer, now)
	if err != nil || len(deleted) == 0 {
		return 0, err
	}
	if err := s.commitSnapshotCandidateLocked(database, c.next, "memory_delete"); err != nil {
		return 0, err
	}
	s.writerDecision("memory_delete", database, "", writer)
	s.settleDeletedLocked(deleted, writer, now)
	return len(deleted), nil
}

// stageDeleteTypeLocked takes every memory of memoryType, and the edges that
// reach it, out of the candidate c.
func (s *Store) stageDeleteTypeLocked(ctx context.Context, c *engineCOW, memoryType string, writer seam.WriterStamp, now time.Time) ([]citationStage, error) {
	c.memories()
	c.edges()
	var deleted []citationStage
	for id, memory := range c.base.Memories {
		if memory == nil || memory.MemoryType != memoryType {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, err := deleteMemoryCandidate(c.next, id); err != nil {
			return nil, err
		}
		stage, _, err := s.stageCitationEdgesLocked(c.database, c.base, c.next, id, now, writer, nil)
		if err != nil {
			return nil, err
		}
		deleted = append(deleted, stage)
	}
	return deleted, ctx.Err()
}

// settleDeletedLocked settles the citations of a committed bulk delete. A
// memory no citation row touches has nothing to settle, and settling it would
// write one INFO line per memory.
func (s *Store) settleDeletedLocked(deleted []citationStage, writer seam.WriterStamp, now time.Time) {
	s.cite.settled(now)
	for _, stage := range deleted {
		if _, pending := s.cite.pending[stage.plan.source]; !pending && stage.localRemoved == 0 && !s.citationCrossRowsFor(stage.plan) {
			continue
		}
		s.settleCitationEdgesLocked("", "delete", stage, writer, now)
	}
}
