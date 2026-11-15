package conversation

// Caller holds flight.mu. A release is never authority to undo a dispatch,
// bound provider attempt, or working-turn link that already exists.
func inboxClaimStillPreExposureLocked(f *flightMemory, a *inboxClaimAttempt) bool {
	if a.boundary == "next_turn" {
		if _, found := dispatchIntentFor(string(a.operation)); found {
			return false
		}
		for _, id := range a.items {
			if r := f.inbox[id]; r == nil || r.claim != a || r.attempt != "" {
				return false
			}
		}
		return true
	}
	if a.boundary != "tool_round" {
		return false
	}
	work.mu.Lock()
	defer work.mu.Unlock()
	for _, saved := range work.turns[a.operation] {
		for _, link := range saved.turn.ControlLinks {
			for _, id := range a.items {
				if link.InboxItemID == id {
					return false
				}
			}
		}
	}
	return true
}
