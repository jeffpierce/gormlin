package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// projectVerifiedPendingCapture publishes only while the shared job revision
// is pinned and this exact pending lease remains reserved. The caller has
// already verified the frozen attempt and synced its retained envelope. This
// function performs no I/O or callbacks while the short pin is held.
func projectVerifiedPendingCapture(ctx context.Context, st *childState, lease *childCapturePendingLease, snapshot pendingCaptureSnapshot, pin *jobfiles.FinalizationPin) (func(), error) {
	return projectClaimedPendingCapture(ctx, st, lease, snapshot, pin, nil)
}

func projectClaimedPendingCapture(ctx context.Context, st *childState, lease *childCapturePendingLease, snapshot pendingCaptureSnapshot, pin *jobfiles.FinalizationPin, claim *jobfiles.UncertainWrite) (func(), error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := validatePendingCaptureProjection(st, snapshot); err != nil {
		return nil, err
	}
	childCapturePending.Lock()
	defer childCapturePending.Unlock()
	entry := lease.entry
	if entry == nil || childCapturePending.origins[pendingCaptureMapKey(entry.root, entry.command.ChildWorkOriginID)] != entry || !entry.busy || entry.wake != lease.claim || entry.command != snapshot.Command || entry.producer != snapshot.Producer || entry.resultID != snapshot.Observation.ResultID {
		return nil, pendingCaptureConflict()
	}
	if entry.hold != nil && entry.hold.pin != pin {
		return nil, pendingCaptureConflict()
	}
	var release func()
	var markerCleanup func()
	if claim != nil {
		guard, err := claim.TryCommit(ctx)
		if err != nil {
			return nil, err
		}
		release = guard.Release
		markerCleanup, err = guard.Resolve()
		if err != nil {
			release()
			return nil, err
		}
	} else {
		var err error
		release, err = pin.TryCommit(ctx)
		if err != nil {
			return nil, err
		}
	}
	defer release()
	obs := snapshot.Observation
	st.results[obs.ResultID] = obs
	if obs.ResultSequence > st.resultSeq {
		st.resultSeq = obs.ResultSequence
	}
	delete(childCapturePending.origins, pendingCaptureMapKey(entry.root, entry.command.ChildWorkOriginID))
	for id := range entry.aliases {
		delete(childCapturePending.commands, pendingCaptureMapKey(entry.root, id))
		childCapturePending.aliases--
	}
	childCapturePending.bytes -= entry.bytes
	var cleanup func()
	if entry.hold != nil {
		entry.hold.retained.Store(false)
		cleanup = entry.hold.close
		entry.hold = nil
	}
	entry.busy = false
	close(entry.wake)
	return func() {
		if markerCleanup != nil {
			markerCleanup()
		}
		if cleanup != nil {
			cleanup()
		}
	}, nil
}
