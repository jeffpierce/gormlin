package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// liveTranscriptPins names the conversations in use in this process, each
// with why: an attachment that is not closed (a chat open on a screen or the
// phone), an active dispatch (a turn running), or an inbox item that is
// waiting, being prepared or claimed by a delivery, or being queued. This is
// the process's own record of use; whether a transcript happens to be parsed
// in memory (the parse cache) is not.
//
// It takes the live, journal and inbox locks one at a time and holds none of
// them together or with a transcript lock, so any goroutine that holds no
// transcript lock may call it.
func liveTranscriptPins() map[string]string {
	pins := map[string]string{}
	live.mu.Lock()
	for _, a := range live.attachments {
		if !a.Closed {
			pins[string(a.ConversationID)] = "attachment"
		}
	}
	live.mu.Unlock()
	journal.mu.Lock()
	for _, in := range journal.intents {
		if in.Active {
			pins[in.ConversationID] = "running_turn"
		}
	}
	journal.mu.Unlock()
	f := processFlight
	f.mu.Lock()
	for _, r := range f.inbox {
		if r.claim != nil || r.item.State == seam.InboxStatePending || r.item.State == seam.InboxStatePreparing {
			pins[string(r.item.ConversationID)] = "inbox"
		}
	}
	for _, r := range f.inboxSubmissions {
		pins[string(r.item.ConversationID)] = "inbox"
	}
	for _, item := range f.appending {
		pins[string(item.ConversationID)] = "inbox"
	}
	f.mu.Unlock()
	return pins
}
