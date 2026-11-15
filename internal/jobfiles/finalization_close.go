package jobfiles

// Close requests release. It may acquire the Jobs placement mutex and must be
// called after owner projection locks. A marker owning this exact pin retains
// it until resolution; an active guard completes cleanup on guard release.
func (p *FinalizationPin) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	guarded := p.guarded
	if !guarded {
		p.root.mu.Lock()
		pending := p.root.uncertainWrites[p.id]
		if pending != nil && pending.originalPin == p {
			p.closeRequested = true
			p.root.mu.Unlock()
			p.mu.Unlock()
			return
		}
		p.root.mu.Unlock()
	}
	p.closed = true
	p.mu.Unlock()
	if !guarded {
		p.dropWatch()
	}
}

func (p *FinalizationPin) finishRequestedClose() {
	if p == nil {
		return
	}
	p.mu.Lock()
	requested := p.closeRequested
	p.mu.Unlock()
	if requested {
		p.Close()
	}
}

// TryClose releases an observation without waiting for either the pin, the
// shared Jobs mutex or the root registry. Busy leaves the exact observation
// and its authority hold intact; retain it and retry outside owner locks.
// A nil result means cleanup has completed, including the authority release.
func (p *FinalizationPin) TryClose() error {
	if p == nil {
		return nil
	}
	if !p.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer p.mu.Unlock()
	if p.released {
		return nil
	}
	if p.closed || p.guarded || !p.root.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer p.root.mu.Unlock()
	if pending := p.root.uncertainWrites[p.id]; pending != nil && pending.originalPin == p {
		return ErrWriteUnconfirmed
	}
	if !rootAuthorities.TryLock() {
		return ErrFinalizationBusy
	}
	defer rootAuthorities.Unlock()
	root := p.root
	if rootAuthorities.byKey[root.key] != root || root.refs < 1 {
		panic("jobfiles: unbalanced root authority release")
	}
	if root.finalization[p.id] == p.watch {
		p.watch.refs--
		if p.watch.refs == 0 {
			delete(root.finalization, p.id)
		}
	}
	root.refs--
	if root.refs == 0 {
		delete(rootAuthorities.byKey, root.key)
	}
	p.closed, p.released = true, true
	return nil
}

func (p *FinalizationPin) dropWatch() {
	root := p.root
	root.mu.Lock()
	if root.finalization[p.id] == p.watch {
		p.watch.refs--
		if p.watch.refs == 0 {
			delete(root.finalization, p.id)
		}
	}
	root.mu.Unlock()
	p.finish()
	p.mu.Lock()
	p.released = true
	p.mu.Unlock()
}
