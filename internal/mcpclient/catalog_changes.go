package mcpclient

// Every notification invalidates the snapshot, even while a refresh is queued
// or running. A response only covers the epoch observed when its request began.
func (s *runtimeSession) notifyCatalogChanged() {
	s.mu.Lock()
	s.catalogEpoch++
	s.catalogStale = true
	s.catalogCause = "remote_tool_list_changed"
	s.mu.Unlock()
	s.moved.note("tool_list_changed") // the list now reads stale
	s.queueCatalogChange()
}

// listChanged routes a server's list-changed notice: tools to the catalog,
// prompts and resources to the session's offers. All are refreshed by the
// manager's one refresh loop.
func (s *runtimeSession) listChanged(list string) {
	if list == "tools" {
		s.notifyCatalogChanged()
		return
	}
	if s.conversation != "" {
		// A conversation's session keeps only its tool list; the server's
		// own connection hears the same notice for prompts and resources.
		return
	}
	s.offers.changed(list)
	s.moved.note(list + "_list_changed")
	s.queueCatalogChange()
}

// catalogDirty reports a tool-list notice no refresh has begun from yet.
func (s *runtimeSession) catalogDirty() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.catalogEpoch != s.catalogAttempt
}

func (s *runtimeSession) queueCatalogChange() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil || s.retired || s.changedPending || (s.catalogEpoch == s.catalogAttempt && (s.offers == nil || !s.offers.dirty())) {
		return
	}
	select {
	case s.changed <- s:
		s.changedPending = true
	default:
		// The queue is full, so the manager is busy with it: once it drains the
		// queue it sweeps every dirty session (refreshLoop). Saturation cannot
		// discard an invalidation or spawn an unbounded number of waiting goroutines.
	}
}

func (s *runtimeSession) clearChanged() {
	s.mu.Lock()
	s.changedPending = false
	s.mu.Unlock()
}

func (m *Manager) queueCatalogChanges() {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, e := range m.servers {
		if e.runtimeEnabled && e.current != nil {
			e.current.queueCatalogChange()
		}
	}
}
