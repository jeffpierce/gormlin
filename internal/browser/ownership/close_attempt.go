package ownership

import (
	"context"
	"fmt"
)

// SuspendForClose revokes work without changing the saved AutoAcquire intent.
// It deliberately leaves the durability writer and physical takeover path live.
func (a *Authority) SuspendForClose() error {
	if !a.beginOperation() {
		a.mu.RLock()
		cleared := a.closeNativeCleared
		a.mu.RUnlock()
		if cleared {
			return nil
		}
		return fmt.Errorf("browser ownership: retired before native input release")
	}
	defer a.operations.Done()
	a.mu.Lock()
	s := clone(a.state)
	if s.Cause == "host_closing" && s.State == "unavailable" && a.closeNativeCleared {
		a.mu.Unlock()
		return nil
	}
	if s.Cause != "host_closing" {
		s.Revision++
		s.PreviousOwner = s.Owner
		s.Owner = nil
		s.ExpiresAt = nil
		s.Resumable = false
		s.EffectUnobserved = s.EffectUnobserved || a.state.Owner != nil
		s.State = "transition"
		s.Cause = "host_closing"
		a.closeNativeCleared = false
		a.setLocked(s)
	}
	a.mu.Unlock()
	a.notify()
	err := a.nativeEpoch(context.Background(), s.Revision, "")
	a.mu.Lock()
	if a.state.Revision == s.Revision {
		s = clone(a.state)
		s.State = "unavailable"
		a.closeNativeCleared = err == nil
		a.setLocked(s)
	}
	a.mu.Unlock()
	a.notify()
	return err
}
func (a *Authority) ResumeAfterDeclinedClose() {
	a.mu.Lock()
	if !a.closing && a.state.Cause == "host_closing" {
		a.closeNativeCleared = false
		s := clone(a.state)
		s.Revision++
		s.State = "human"
		s.Cause = "close_declined"
		s.Owner = nil
		s.Resumable = false
		a.setLocked(s)
	}
	a.mu.Unlock()
	a.notify()
}
