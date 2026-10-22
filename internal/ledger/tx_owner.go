package ledger

// BelongsTo qualifies a live caller-owned write transaction for an authority
// sharing this exact ledger handle. It reveals neither the database nor its
// path. Callers still own serial use and the final Commit or Rollback.
func (w *WriteTx) BelongsTo(owner *Ledger) bool {
	if w == nil || owner == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.done && w.owner == owner
}

// BelongsTo qualifies a live read snapshot for authorities sharing one ledger.
// Callers own serial use and Close; no database handle or path is exposed.
func (r *ReadTx) BelongsTo(owner *Ledger) bool {
	if r == nil || owner == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.done && r.owner == owner
}
