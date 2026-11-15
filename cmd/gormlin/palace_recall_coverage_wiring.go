package main

import "log/slog"

// bindRecallCoverage shares the same projection owner with the recall pipeline
// before either surface starts accepting requests.
func (w palaceMaintenanceWiring) bindRecallCoverage(recall palaceRecallWiring, log *slog.Logger) {
	if recall.Service == nil {
		return
	}
	reader, ok := w.coverage.(*indexCoverageReader)
	if !ok || reader == nil || reader.projection == nil {
		recall.Service.SetIndexCoverage(nil)
		if log != nil {
			log.Warn("palace recall coverage owner not shared", "module", "palace.recall", "cause", "coverage_owner_unavailable")
		}
		return
	}
	recall.Service.SetIndexCoverage(reader.projection)
}
