package mcpclient

// Close cancels and joins preparations, catalog notifications and all owned
// sessions, including generations retained for accepted in-flight calls.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() { m.closeOwned() })
	return m.closeErr
}

func (m *Manager) closeOwned() {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	for _, entry := range m.servers {
		invalidatePreparation(entry)
		entry.current = nil
		entry.runtimeEnabled = false
		entry.state = "stopped"
	}
	m.mu.Unlock()
	m.statusMoved("", "manager_closed")

	m.prepWG.Wait()
	<-m.loopDone
	m.mu.Lock()
	sessions := make([]*runtimeSession, 0, len(m.sessions))
	for session := range m.sessions {
		sessions = append(sessions, session)
	}
	m.mu.Unlock()
	for _, session := range sessions {
		session.retire(true)
	}
	for _, session := range sessions {
		<-session.done
	}
}
