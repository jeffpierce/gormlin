package main

// Observer-only workers cannot depend on cancellation performed after the
// final body join. Actual native retirement is their independent final stop.
func (b *browserWiring) browserRetirementSignal() <-chan struct{} {
	b.mu.Lock()
	adapter := b.adapter
	b.mu.Unlock()
	if adapter == nil || adapter.host == nil {
		return nil
	}
	return adapter.host.Retired()
}
