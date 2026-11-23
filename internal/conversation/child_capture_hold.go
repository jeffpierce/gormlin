package conversation

import (
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pendingCaptureHold retains the original authority generation and the
// original-attempt revision throughout an ambiguous write. Its close may
// block briefly and must run outside child, pending and finalization locks.
type pendingCaptureHold struct {
	store            *jobfiles.Store
	pin              *jobfiles.FinalizationPin
	releaseAuthority func()
	once             sync.Once
	retained         atomic.Bool
}

// Include captures waiting to enter the closeout boundary in the same bounded
// budget as unresolved captures; never evict a retained attempt.
var pendingCaptureHolds struct {
	sync.Mutex
	count int
}

// closeIfDetached is called by the original capture after its outer locks are
// gone. An entry still registered (a write in flight) keeps ownership until it ends.
func (hold *pendingCaptureHold) closeIfDetached() {
	if hold != nil && !hold.retained.Load() {
		hold.close()
	}
}

func beginPendingCaptureHold(jobs *jobfiles.Store, origin seam.OpaqueID) (*pendingCaptureHold, error) {
	if jobs == nil {
		return nil, producerUnavailable("child_capture_home_missing")
	}
	pendingCaptureHolds.Lock()
	if pendingCaptureHolds.count >= maxPendingChildCaptures {
		pendingCaptureHolds.Unlock()
		return nil, pendingCaptureConflict()
	}
	pendingCaptureHolds.count++
	pendingCaptureHolds.Unlock()
	ready := false
	var release func()
	var pin *jobfiles.FinalizationPin
	defer func() {
		if !ready {
			defer releasePendingCaptureHoldSlot()
			if release != nil {
				defer release()
			}
			if pin != nil {
				pin.Close()
			}
		}
	}()
	release, err := jobs.RetainAuthority()
	if err != nil {
		return nil, err
	}
	pin, err = jobs.BeginFinalization(string(origin))
	if err != nil {
		return nil, err
	}
	ready = true
	return &pendingCaptureHold{store: jobs, pin: pin, releaseAuthority: release}, nil
}

func releasePendingCaptureHoldSlot() {
	pendingCaptureHolds.Lock()
	pendingCaptureHolds.count--
	pendingCaptureHolds.Unlock()
}

func (hold *pendingCaptureHold) close() {
	if hold == nil {
		return
	}
	hold.once.Do(func() {
		defer releasePendingCaptureHoldSlot()
		if hold.releaseAuthority != nil {
			defer hold.releaseAuthority()
		}
		if hold.pin != nil {
			hold.pin.Close()
		}
	})
}
