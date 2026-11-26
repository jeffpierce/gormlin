package main

// Capture refuses even pending or retiring secure sessions: their native
// surfaces may exist before/after the tab map entry. No native work or long
// capture holds these state locks. A session change invalidates the retained
// token even if the secure tab has closed by the end of capture.
func (b *browserWiring) harnessCaptureState() harnessCaptureState {
	s := &b.secure
	s.mu.Lock()
	state := harnessCaptureState{
		blocked: s.starting || s.creating > 0 || s.retiring || s.profile != nil || s.mode != "",
		changed: s.changed,
	}
	s.mu.Unlock()
	state.blocked = state.blocked || b.anySecureTab()
	b.mu.Lock()
	state.privateRevision, state.privateChangedTab = b.privateAccessRevision, b.privateAccessChangedTab
	for _, tab := range b.tabs {
		if tab.Private && !tab.AgentReadable {
			state.privateBlockedTab = tab.ID
			break
		}
	}
	b.mu.Unlock()
	return state
}
