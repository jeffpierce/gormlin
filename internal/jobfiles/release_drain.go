package jobfiles

import "time"

// A single root-scoped worker handles only already-reserved slots. There is
// no per-retry goroutine or durable service. The existing 64-slot root bound
// bounds its work, and it exits once that root has no reserved slots.
type releaseDrainOwner struct {
	root  *rootAuthority
	wake  chan struct{}
	slots map[*FinalizationRelease]struct{}
}

func (r *FinalizationRelease) signalDrain() {
	if r == nil || r.wake == nil {
		return
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (d *releaseDrainOwner) run() {
	for {
		<-d.wake
		for {
			d.root.releaseDrainMu.Lock()
			if d.root.releaseDrain != d {
				d.root.releaseDrainMu.Unlock()
				return
			}
			if len(d.slots) == 0 {
				d.root.releaseDrain = nil
				d.root.releaseDrainMu.Unlock()
				return
			}
			slots := make([]*FinalizationRelease, 0, len(d.slots))
			for slot := range d.slots {
				slots = append(slots, slot)
			}
			d.root.releaseDrainMu.Unlock()
			busy := false
			for _, slot := range slots {
				if !slot.transferred.Load() || (slot.handoff && !slot.ready.Load()) {
					continue
				}
				if err := slot.TryRelease(); err != nil {
					busy = true
				}
			}
			if !busy {
				break
			}
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-d.wake:
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
			case <-timer.C:
			}
		}
	}
}
