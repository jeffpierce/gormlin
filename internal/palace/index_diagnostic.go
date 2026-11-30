package palace

// The index owner's receipt lines for work outside a worker attempt (start,
// control, boot resume, the automatic queue). A worker attempt writes one
// unit event instead (index_run_unit.go).

func (s *IndexService) indexDiagnostic(level, runID, database, outcome, cause string) {
	s.store.semanticDiagnostic(level, "palace index maintenance", "module", "palace", "receipt", true, "action", "index", "run_id", runID, "database", database, "outcome", outcome, "cause", cause)
}

func (s *IndexService) indexRecordDiagnostic(level string, run indexRun, target indexTarget, outcome, cause string) {
	s.store.semanticDiagnostic(level, "palace index maintenance", "module", "palace", "receipt", true,
		"action", "index_record", "run_id", run.RunID, "database", run.Database, "memory_id", target.MemoryID,
		"source_updated_at", target.UpdatedAt, "config_revision", run.Profile.ConfigRevision,
		"model", run.Profile.Model, "model_digest", run.Profile.ModelDigest, "outcome", outcome, "cause", cause)
}
