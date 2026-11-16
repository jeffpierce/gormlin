package review

// unlock releases the book and then tells the pushed views that a run's review
// file changed: the file is a sidecar of the run's DAG job, so the views of
// DAG runs (the run's artifacts among them) read again.
func (b *book) unlock() {
	written := b.written
	b.written = 0
	b.mu.Unlock()
	if written > 0 && b.jobs != nil {
		b.jobs.SidecarChanged("dag")
	}
}
