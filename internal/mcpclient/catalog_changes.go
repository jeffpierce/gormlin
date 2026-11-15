package mcpclient

// Every notification invalidates the snapshot, even while a refresh is queued
// or running. A response only covers the epoch observed when its request began.
func (s *runtimeSession) notifyCatalogChanged() {
	s.mu.Lock()
	s.catalogEpoch++
	s.catalogStale = true
	s.catalogCause = "remote_tool_list_changed"
	s.mu.Unlock()
	s.queueCatalogChange()
}

func (s *runtimeSession) queueCatalogChange() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil || s.retired || s.changedPending || s.catalogEpoch == s.catalogAttempt {
		return
	}
	select {
	case s.changed <- s:
		s.changedPending = true
	default:
		// The manager periodically retries dirty sessions; queue saturation cannot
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
