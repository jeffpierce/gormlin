package palace

// citation_edges_snapshot.go - citation upkeep for the memory writes that
// persist a whole snapshot instead of a journal frame: the agent bundle save
// (agent_entries_atomic.go), agent retire/restore (agent_retire_transition.go),
// the browser answer import (answer_import.go) and maintenance repair_subjects
// (maintenance_repair_apply.go). Same two halves as citation_edges_write.go:
// stage applies the same-database rows to the candidate, so they persist in
// the very snapshot that carries the memories (no frame needed), and settle,
// after that snapshot persisted, writes the cross-database rows or records the
// source pending for the retry loop. Each source logs its own
// "palace citation edges" receipt with the caller's action.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// stageCitationSnapshotLocked stages every written id into candidate. prior is
// the database before the write.
func (s *Store) stageCitationSnapshotLocked(database string, prior, candidate *snapshotData, ids []int64, now time.Time, writer seam.WriterStamp) ([]citationStage, error) {
	stages := make([]citationStage, 0, len(ids))
	for _, id := range ids {
		stage, _, err := s.stageCitationEdgesLocked(database, prior, candidate, id, now, writer, nil) // candidate is a whole cloneSnapshot
		if err != nil {
			return nil, err
		}
		stages = append(stages, stage)
	}
	return stages, nil
}

// settleCitationSnapshotLocked runs settle for each staged source once the
// snapshot persisted.
func (s *Store) settleCitationSnapshotLocked(action string, stages []citationStage, writer seam.WriterStamp, now time.Time) {
	for _, stage := range stages {
		s.settleCitationEdgesLocked(writer.OperationID, action, stage, writer, now)
	}
}
