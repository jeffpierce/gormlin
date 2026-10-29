package seam

// DropUnansweredStoppedTurns returns a detached copy of entries without each
// cancelled entry that holds no assistant content, and the number left out.
// Such an entry is a stopped request with no reply; replayed, it is a bare
// user turn that the provider merges with the next message, so the model
// answers the stopped request and reads the operator's new message as text
// embedded after it. A stopped entry with partial reply text stays: it is a
// user/assistant pair. The durable transcript is untouched.
func DropUnansweredStoppedTurns(entries []TranscriptEntry) ([]TranscriptEntry, int) {
	out := make([]TranscriptEntry, 0, len(entries))
	for _, e := range entries {
		if e.Outcome == OutcomeCancelled && !hasAssistantContent(e) {
			continue
		}
		out = append(out, e)
	}
	return out, len(entries) - len(out)
}

func hasAssistantContent(e TranscriptEntry) bool {
	if e.WorkingTurns != nil {
		for _, t := range e.WorkingTurns.Turns {
			if t.Role == WorkingTurnAssistant && len(t.Content.Blocks) > 0 {
				return true
			}
		}
		return false
	}
	return e.Response != nil && len(e.Response.Blocks) > 0
}
