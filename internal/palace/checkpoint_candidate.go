package palace

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// commitSnapshotCandidateLocked commits a whole-state mutation, including its
// pending work. Errors invalidate rather than republish a possibly older cache.
func (s *Store) commitSnapshotCandidateLocked(database string, candidate *snapshotData, trigger string) error {
	s.engines[database] = candidate
	if err := s.checkpointLocked(database, trigger); err != nil {
		delete(s.engines, database)
		return err
	}
	return nil
}

// A checkpoint may change fields not represented by memory frames. If it is
// still at the journal base, give it a later sequence before replacing bytes:
// the old WAL must remain replayable if resetting its header fails.
func (s *Store) prepareCheckpointSequenceLocked(database string, engine *snapshotData) error {
	raw, err := os.ReadFile(journalPath(s.dir, database))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	header, _, highest, _, err := parseJournal(raw)
	if err != nil {
		return err
	}
	if header.Database != database || header.LineageID != engine.PersistenceLineageID || highest > engine.AppliedWALSequence {
		return errors.New("palace: checkpoint journal identity or sequence mismatch")
	}
	if engine.AppliedWALSequence == header.BaseSequence {
		if engine.AppliedWALSequence == ^uint64(0) {
			return errors.New("palace: checkpoint sequence exhausted")
		}
		engine.AppliedWALSequence++
	}
	return nil
}

type checkpointOutcomeError struct {
	cause   error
	outcome string
}

func (e *checkpointOutcomeError) Error() string {
	return fmt.Sprintf("palace: %s; check which changes were saved on disk: %v", e.outcome, e.cause)
}
func (e *checkpointOutcomeError) Unwrap() error { return e.cause }

func queueAutoEmbed(candidate *snapshotData, database string, memory Memory) {
	updated := memory.UpdatedAt.UTC().Format(time.RFC3339Nano)
	candidate.AutoEmbeds[memory.ID] = autoEmbedJob{UpdatedAt: updated, State: "queued", CommandID: autoEmbedCommandID(database, memory.ID, updated)}
}
