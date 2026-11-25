package palace

// Index runs are ordered by their Sequence, a per-database counter assigned
// when a run is first saved (nextIndexRunSequence), never by their CreatedAt
// clock reading: a clock step must not make status show an older run or boot
// resume the wrong interrupted run (K3 wall-clock survey row 13).

// Run-order bases, logged with every pick.
const (
	indexOrderSequence = "run_sequence"
	// Runs saved before Sequence existed carry 0; among themselves only their
	// recorded creation time orders them. Any sequenced run is newer than all of them.
	indexOrderLegacy = "legacy_created_at"
)

// nextIndexRunSequence is one past the highest Sequence among the database's
// saved runs. The store lock is held.
func nextIndexRunSequence(engine *snapshotData) uint64 {
	var top uint64
	for _, run := range engine.IndexRuns {
		if run.Sequence > top {
			top = run.Sequence
		}
	}
	return top + 1
}

// indexRunNewer reports whether a was saved after b.
func indexRunNewer(a, b indexRun) bool {
	if a.Sequence != b.Sequence {
		return a.Sequence > b.Sequence
	}
	if a.CreatedAt != b.CreatedAt { // both legacy (Sequence 0)
		return a.CreatedAt > b.CreatedAt
	}
	return a.RunID > b.RunID
}

// latestIndexRun is the newest saved run of database, how it was ordered, and
// how many runs were compared. The store lock is held.
func latestIndexRun(engine *snapshotData, database string) (run indexRun, basis string, candidates int, ok bool) {
	for _, candidate := range engine.IndexRuns {
		if candidate.Database != database {
			continue
		}
		candidates++
		if !ok || indexRunNewer(candidate, run) {
			run, ok = candidate, true
		}
	}
	basis = indexOrderSequence
	if ok && run.Sequence == 0 {
		basis = indexOrderLegacy
	}
	return run, basis, candidates, ok
}

// logLatestRunPick records which run "the current run" resolved to. level is
// "info" for decisions that act on it and "debug" for status reads.
func (s *IndexService) logLatestRunPick(level, purpose, database string, run indexRun, basis string, candidates int) {
	if s == nil || s.store == nil || s.store.log == nil {
		return
	}
	args := []any{"module", "palace", "action", "index_latest_run", "purpose", purpose, "database", database, "run_id", run.RunID,
		"run_sequence", run.Sequence, "order_basis", basis, "candidates", candidates, "state", run.State, "attempt", run.Attempt}
	if level == "debug" {
		s.store.log.Debug("palace index latest run picked", args...)
		return
	}
	s.store.log.Info("palace index latest run picked", args...)
}
