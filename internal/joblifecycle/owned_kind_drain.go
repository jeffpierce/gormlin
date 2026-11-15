package joblifecycle

import (
	"errors"
	"sync"
	"time"
)

var ErrKindDrainCapacity = errors.New("job kind drain capacity is full; retry registration")

const maxKindDrainSlots = 64

// The single process-scoped worker owns only pre-reserved transferred tokens.
// Pending lifecycle effects are never replayed by this owner.
var kindDrain = struct {
	sync.Mutex
	slots map[*KindRegistration]struct{}
	wake  chan struct{}
}{slots: make(map[*KindRegistration]struct{}), wake: make(chan struct{}, 1)}
var kindDrainStarted sync.Once

func reserveKindDrain(r *KindRegistration) error {
	kindDrain.Lock()
	defer kindDrain.Unlock()
	if len(kindDrain.slots) >= maxKindDrainSlots {
		return ErrKindDrainCapacity
	}
	kindDrain.slots[r] = struct{}{}
	kindDrainStarted.Do(func() { go runKindDrain() })
	return nil
}
func signalKindDrain() {
	select {
	case kindDrain.wake <- struct{}{}:
	default:
	}
}
func forgetKindDrain(r *KindRegistration) {
	kindDrain.Lock()
	delete(kindDrain.slots, r)
	kindDrain.Unlock()
	r.doneOnce.Do(func() { close(r.done) })
}

// Transfer makes the pre-reserved process owner responsible for retaining
// and retrying this exact token. Done closes only after actual detachment.
func (r *KindRegistration) Transfer() {
	if r == nil {
		return
	}
	r.closingIntent.Store(true)
	r.transferred.Store(true)
	signalKindDrain()
}
func (r *KindRegistration) Done() <-chan struct{} {
	if r == nil {
		return nil
	}
	return r.done
}

func runKindDrain() {
	for range kindDrain.wake {
		for {
			kindDrain.Lock()
			var work []*KindRegistration
			for r := range kindDrain.slots {
				if r.transferred.Load() {
					work = append(work, r)
				}
			}
			kindDrain.Unlock()
			if len(work) == 0 {
				break
			}
			busy := false
			for _, r := range work {
				func() {
					defer func() {
						if recover() != nil {
							busy = true
						}
					}()
					if err := r.TryClose(); err != nil {
						busy = true
					}
				}()
			}
			if !busy {
				continue
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-kindDrain.wake:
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
