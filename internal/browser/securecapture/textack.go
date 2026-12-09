package securecapture

import "sync"

// TextAck keeps the window out of screen capture until the shell has shown
// that a secure page's own dialog text is off screen. Each browser state post
// gets a sequence number and says whether it carries such text; the shell
// reports a sequence once it has painted it with no such text left on screen.
// The exclusion may be released only after an acknowledgement newer than the
// last post that carried the text. Without an acknowledgement it stays on.
type TextAck struct {
	mu                   sync.Mutex
	posted, shown, acked uint64
}

// Posted numbers the next state post; shown says it carries a secure page's
// dialog text.
func (a *TextAck) Posted(shown bool) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.postLocked(shown)
}

// Publish makes the protection check and sequence assignment indivisible
// with respect to releasing the native window's exclusion.
func (a *TextAck) Publish(build func() bool) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.postLocked(build())
}

// Release runs on the native UI thread. Serialize the final acknowledgement
// check and the native change with publishing another text-bearing state.
func (a *TextAck) Release(apply func()) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.clearLocked() {
		return false
	}
	apply()
	return true
}

func (a *TextAck) postLocked(shown bool) uint64 {
	a.posted++
	if shown {
		a.shown = a.posted
	}
	return a.posted
}

// Rendered records the shell's report that it painted state seq with no
// secure dialog text on screen. A report for a sequence that was never posted
// is ignored. It returns true when this report is what makes Clear true.
func (a *TextAck) Rendered(seq uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if seq == 0 || seq > a.posted || seq <= a.acked {
		return false
	}
	was := a.clearLocked()
	a.acked = seq
	return !was && a.clearLocked()
}

// Clear reports whether no secure dialog text can still be on screen: none
// was ever posted, or the shell acknowledged a later post without it.
func (a *TextAck) Clear() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clearLocked()
}

func (a *TextAck) clearLocked() bool { return a.shown == 0 || a.acked > a.shown }
