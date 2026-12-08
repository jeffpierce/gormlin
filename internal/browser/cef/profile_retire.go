//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"
import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
)

type ProfileRetireObservation struct {
	Generation        SecureGeneration
	Declined, Retired bool
	Native            NativeOwnership
	Error             error
}
type ProfileRetireTicket struct {
	host      *Host
	state     retainedObservation[ProfileRetireObservation]
	attempt   uint64
	advanceMu sync.Mutex
	running   bool
	retry     bool
	// forced: a sign-out retires this profile and no page may keep it (RetireSecureForced). Once set it stays.
	forced atomic.Bool
}

func (t *ProfileRetireTicket) Observe() (ProfileRetireObservation, <-chan struct{}) {
	return t.state.observe()
}
func (t *ProfileRetireTicket) Wait(ctx context.Context) (ProfileRetireObservation, error) {
	o, err := waitObservation(ctx, &t.state, func(o ProfileRetireObservation) bool { return o.Retired || o.Declined || o.Error != nil })
	if err != nil {
		return o, err
	}
	if o.Declined {
		return o, ErrCloseDeclined
	}
	return o, o.Error
}
func (h *Host) RetireSecure(g SecureGeneration) *ProfileRetireTicket {
	return h.retireSecure(g, false)
}

// RetireSecureForced retires the secure profile for a sign-out: no page may keep it. Its pages' leave prompts are
// answered Leave natively, before any owner sees them (popups and DevTools included), and a close a page declined
// earlier is closed again. A retirement already under way becomes forced.
func (h *Host) RetireSecureForced(g SecureGeneration) *ProfileRetireTicket {
	return h.retireSecure(g, true)
}

func (h *Host) retireSecure(g SecureGeneration, forced bool) *ProfileRetireTicket {
	h.initLifecycle()
	h.life.mu.Lock()
	p := h.profileState(g)
	if old := p.retire; old != nil {
		o, _ := old.Observe()
		if !o.Declined {
			h.life.mu.Unlock()
			if forced && !old.forced.Swap(true) {
				// The native retirement runs again, forced: a running drive is woken to it, an idle one restarts.
				old.Advance()
				h.wakeLifecycle()
			} else if o.Error != nil {
				old.Advance()
			}
			return old
		}
	}
	h.life.sequence++
	attempt := h.life.sequence
	if h.life.attempt != nil {
		attempt = h.life.attempt.id.sequence
	}
	t := &ProfileRetireTicket{host: h, attempt: attempt}
	t.forced.Store(forced)
	t.state.value = ProfileRetireObservation{Generation: g, Native: NativePending}
	p.retire = t
	h.life.mu.Unlock()
	if !g.Valid() || g.epoch != h.life.epoch {
		t.state.update(func(o *ProfileRetireObservation) { o.Error = fmt.Errorf("cef: invalid secure retirement generation") })
		return t
	}
	t.Advance()
	return t
}
func (t *ProfileRetireTicket) Advance() {
	o, _ := t.Observe()
	if !o.Generation.Valid() || o.Generation.epoch != t.host.life.epoch || o.Retired || o.Declined || o.Native == NativeTransferred {
		return
	}
	t.advanceMu.Lock()
	defer t.advanceMu.Unlock()
	if t.running {
		t.retry = true // Retain an explicit retry racing the prior error publication.
		return
	}
	t.running = true
	t.state.update(func(o *ProfileRetireObservation) { o.Error = nil })
	go t.drive(o.Generation)
}
func (t *ProfileRetireTicket) drive(g SecureGeneration) {
	for {
		t.run(g)
		t.advanceMu.Lock()
		o, _ := t.Observe()
		if !t.retry || o.Retired || o.Declined || o.Native == NativeTransferred {
			t.running, t.retry = false, false
			t.advanceMu.Unlock()
			return
		}
		t.retry = false
		t.state.update(func(o *ProfileRetireObservation) { o.Error = nil })
		t.advanceMu.Unlock()
	}
}
func (t *ProfileRetireTicket) run(g SecureGeneration) {
	h := t.host
	for {
		h.life.mu.Lock()
		changed := h.life.changed
		h.life.mu.Unlock()
		ticket := h.Dispatch(context.Background(), DispatchLifecycle, nil, func() error {
			h.flushProfileReleases()
			forced := C.int(0)
			if t.forced.Load() {
				forced = 1
			}
			state := int(C.shim_profile_retire(C.uint64_t(g.epoch), C.uint64_t(g.token), C.uint64_t(t.attempt), forced))
			t.state.update(func(o *ProfileRetireObservation) {
				switch state {
				case 2:
					o.Native = NativeTransferred
				case 3:
					o.Retired = true
					o.Native = NativeRetired
					o.Error = nil
				case 4:
					o.Declined = true
				default:
					if state < 0 {
						o.Error = fmt.Errorf("cef: secure retirement retained blocker %d", state)
					}
				}
			})
			return nil
		})
		if _, err := ticket.Wait(context.Background()); err != nil {
			t.state.update(func(o *ProfileRetireObservation) {
				if !o.Retired {
					o.Error = err
				}
			})
			return
		}
		o, _ := t.Observe()
		if o.Retired || o.Declined || o.Error != nil {
			return
		}
		// NativeTransferred is not destruction. Final handler release may occur
		// only during host shutdown, so it never blocks the pre-shutdown gate.
		if o.Native == NativeTransferred {
			return
		}
		select {
		case <-changed:
		case <-h.doneCh:
			return
		}
	}
}
