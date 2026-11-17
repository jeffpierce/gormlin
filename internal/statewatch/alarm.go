package statewatch

import "time"

// Alarm is one timer armed for a moment that matters: a due time, a retry, the
// end of a debounce. It is never a fixed-interval tick. Unarmed, C is nil, so a
// select never takes it. An Alarm belongs to one goroutine.
type Alarm struct {
	timer *time.Timer
	at    time.Time
}

// At arms the alarm for at (now, when at has passed), replacing any earlier
// arming.
func (a *Alarm) At(at time.Time) {
	d := time.Until(at)
	if d < 0 {
		d = 0
	}
	if a.timer == nil {
		a.timer = time.NewTimer(d)
	} else {
		a.timer.Reset(d)
	}
	a.at = at
}

// After arms the alarm d from now.
func (a *Alarm) After(d time.Duration) { a.At(time.Now().Add(d)) }

// Stop disarms the alarm.
func (a *Alarm) Stop() {
	if a.timer != nil {
		a.timer.Stop()
	}
	a.at = time.Time{}
}

// C fires once at the armed moment; call Fired after receiving from it.
func (a *Alarm) C() <-chan time.Time {
	if a.at.IsZero() || a.timer == nil {
		return nil
	}
	return a.timer.C
}

// Fired records that the armed moment was received.
func (a *Alarm) Fired() { a.at = time.Time{} }

// Armed reports the moment the alarm is armed for.
func (a *Alarm) Armed() (time.Time, bool) { return a.at, !a.at.IsZero() }
