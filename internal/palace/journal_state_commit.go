package palace

// journal_state_commit.go — how an embed, an automatic-embedding job update,
// an index-run step or a graph link/unlink is persisted (gormlin_bugs:580
// cost 3, :582): one state frame (journal_state_frames.go,
// journal_graph_frames.go) when a frame can carry it, a whole-database
// checkpoint otherwise, with the reason in the checkpoint's trigger.

import "errors"

// stateCommit says how a state change was persisted, for the caller's receipt:
// persisted is wal_frame or checkpoint, sequence the frame's or the checkpoint's.
type stateCommit struct {
	persisted string
	sequence  uint64
}

// stateFrameVerify, when set, checks that replaying frame onto base gives
// candidate exactly. The package's tests set it (journal_state_verify_test.go)
// so every state commit any test makes is checked; nil in the product.
var stateFrameVerify func(base, candidate *snapshotData, frame journalFrame)

// saveStateLocked persists the candidate in s.engines[database], which a commit
// built from base (the engine it read under this same lock hold), as one state
// frame of kind. touch names the memories, automatic jobs and receipts the
// commit replaced or added. The caller keeps its own error handling: on an
// error it drops the engine and the next access reloads what is on disk.
func (s *Store) saveStateLocked(database, kind string, base *snapshotData, touch stateTouch) (stateCommit, error) {
	return s.commitStateFrameLocked(database, kind, base, touch.command, func(candidate *snapshotData) (*stateDelta, string) {
		return buildStateDelta(base, candidate, touch)
	})
}

// commitStateFrameLocked persists s.engines[database], a candidate built from
// base, as one frame of kind whose payload build returns, or names the cause
// it cannot (the commit then checkpoints, with a WARN).
func (s *Store) commitStateFrameLocked(database, kind string, base *snapshotData, command string,
	build func(candidate *snapshotData) (*stateDelta, string)) (stateCommit, error) {
	candidate := s.engines[database]
	if candidate == nil {
		return stateCommit{}, errors.New("palace: database is not loaded")
	}
	trigger := s.stateFrameRefusedLocked(database, base)
	var delta *stateDelta
	if trigger == "" {
		var cause string
		if delta, cause = build(candidate); cause != "" {
			trigger = "unframed_change"
			if s.log != nil {
				s.log.Warn("palace state frame cannot carry this commit; checkpointing the whole database instead",
					"module", "palace", "operation", "state_frame", "database", database, "kind", kind,
					"command_id", command, "cause", cause,
					"effect", "this commit rewrites the whole snapshot; the frame kind is missing a field it changed")
			}
		}
	}
	if trigger != "" {
		if err := s.checkpointLocked(database, trigger); err != nil {
			return stateCommit{}, err
		}
		return stateCommit{persisted: "checkpoint", sequence: candidate.AppliedWALSequence}, nil
	}
	frame := journalFrame{Action: kind, Delta: delta, CommandID: command}
	if stateFrameVerify != nil {
		stateFrameVerify(base, candidate, frame)
	}
	// The append publishes candidate; until then base stays the engine.
	s.engines[database] = base
	if err := s.appendMemoryJournalLocked(database, base, candidate, frame); err != nil {
		return stateCommit{}, err
	}
	return stateCommit{persisted: "wal_frame", sequence: candidate.AppliedWALSequence}, nil
}

// stateFrameRefusedLocked names why a state change must be a checkpoint, or
// "" when a frame can carry it: base is the published, recorded engine of a
// journaled database and the Store is not closing (after Close starts, the
// journal must keep only frames every earlier build replays).
func (s *Store) stateFrameRefusedLocked(database string, base *snapshotData) string {
	p := s.published[database]
	switch {
	case s.ckpt.closing:
		return "after_close"
	case base == nil || base.PersistenceLineageID == "":
		return "legacy_database"
	case p == nil || p.snap != base:
		return "engine_unrecorded"
	}
	return ""
}
