package palace

import (
	"os"
	"path/filepath"
	"time"
)

func (s *Store) journalDiagnostic(operation, database string, frame journalFrame, bytes int, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", operation, "database", database, "command_id", frame.CommandID,
		"action", frame.Action, "sequence", frame.Sequence, "memory_id", frame.Memory.ID,
		"bytes_written", bytes, "snapshot_path", filepath.Join(s.dir, database+".gob"),
		"journal_path", journalPath(s.dir, database), "outcome", outcome, "cause", cause}
	if frame.Delta != nil {
		args = append(args, "persisted", "wal_frame")
		args = append(args, stateDeltaSummary(frame.Delta)...)
		if frame.Delta.Edges != nil {
			args = append(args, "graph_revision", frame.GraphRevision)
		}
	}
	if outcome == "failed" {
		s.log.Error("palace journal", append(args, "effect", "the write is not durable; the engine is reloaded from disk")...)
		return
	}
	// Each operation writes its own INFO receipt; the per-append line is detail.
	s.log.Debug("palace journal", args...)
}

// stateDeltaSummary names what a state frame carries, without its text.
func stateDeltaSummary(d *stateDelta) []any {
	memories := make([]int64, 0, len(d.Memories))
	for id := range d.Memories {
		memories = append(memories, id)
	}
	runs, targets := make([]string, 0, len(d.Runs)), 0
	for _, rd := range d.Runs {
		runs = append(runs, rd.RunID)
		if rd.Whole { // a new run's frame carries every target inside Run
			targets += len(rd.Run.Targets)
		}
		targets += len(rd.Targets) + len(rd.TargetsRemoved)
	}
	out := []any{"vector_memory_ids", memories, "auto_embed_jobs", len(d.AutoEmbeds), "embed_receipts", len(d.Receipts),
		"index_runs", runs, "index_targets_changed", targets}
	if d.Edges != nil {
		out = append(out, "edges_added", len(d.Edges.Added), "edge_keys_removed", len(d.Edges.Removed))
	}
	return out
}

// checkpointReceipt is one committed checkpoint: the trigger that asked for
// it, the journal it folded and the snapshot it wrote, and what it cost.
type checkpointReceipt struct {
	database, trigger            string
	sequence                     uint64
	foldedFrames, carriedFrames  int // -1: not counted (an on-lock checkpoint folds every frame)
	walBytes, walBytesAfter      int64
	snapshotBytes, snapshotPrior int64
	encode, lockHold, total      time.Duration
	offLock                      bool
}

// checkpointCommitted is the one INFO a checkpoint writes.
func (s *Store) checkpointCommitted(r checkpointReceipt) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "checkpoint", "database", r.database, "trigger", r.trigger,
		"sequence", r.sequence, "wal_bytes", r.walBytes, "wal_bytes_after", r.walBytesAfter,
		"snapshot_bytes", r.snapshotBytes, "encode_ms", r.encode.Milliseconds(), "lock_hold_ms", r.lockHold.Milliseconds(),
		"off_lock", r.offLock, "snapshot_path", filepath.Join(s.dir, r.database+".gob"),
		"journal_path", journalPath(s.dir, r.database), "outcome", "committed"}
	if r.offLock {
		args = append(args, "snapshot_bytes_before", r.snapshotPrior, "folded_frames", r.foldedFrames,
			"carried_frames", r.carriedFrames, "total_ms", r.total.Milliseconds())
	}
	s.log.Info("palace checkpoint", args...)
}

// checkpointFailed is the one ERROR a failed checkpoint writes: its cause and
// the files it leaves, which reopen replays; extra is key/value pairs added to it.
func (s *Store) checkpointFailed(database, trigger string, offLock bool, err error, left string, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	s.log.Error("palace checkpoint failed", append([]any{"module", "palace", "operation", "checkpoint", "database", database,
		"trigger", trigger, "off_lock", offLock, "error", err, "left_on_disk", left, "outcome", "failed"}, extra...)...)
}

func fileBytes(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}
