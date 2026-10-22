package diag

// WarningsAfter counts current-session WARN records after afterSeq. ERROR
// stays the Admin rail's badge rule (CountsForBadge); the app-level host
// problem indicator also shows warnings, because degradations are logged at
// WARN and the operator must be able to see that Gormlin is running degraded.
// Imported previous-session rows never count: they are history.
func (r *Ring) WarningsAfter(afterSeq int64) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, entry := range r.current {
		if entry.Level == "WARN" && entry.Seq > afterSeq {
			count++
		}
	}
	return count
}
