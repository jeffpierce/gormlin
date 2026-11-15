package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errLiveSnapshotChanged = errors.New("live target changed during query")

// snapshotLiveInvocation is an internal capability projection, not admission.
// Public query callers must additionally pass the durable actor/source check.
func (a *Authority) snapshotLiveInvocation(ctx context.Context, operation seam.OpaqueID) (*liveInvocation, seam.LiveControlTarget, seam.ProviderLiveControl, error) {
	if ctx == nil {
		return nil, seam.LiveControlTarget{}, nil, errors.New("live query context missing")
	}
	if err := ctx.Err(); err != nil {
		return nil, seam.LiveControlTarget{}, nil, err
	}
	a.mu.Lock()
	if a.live == nil {
		a.mu.Unlock()
		return nil, seam.LiveControlTarget{}, nil, errors.New("live controls unavailable")
	}
	v := a.live.invocations[operation]
	if v == nil || !v.currentLocked() || a.closing {
		a.mu.Unlock()
		return nil, seam.LiveControlTarget{}, nil, errors.New("live invocation owner unavailable")
	}
	target, handle := cloneLiveControlTarget(v.target), v.handle
	a.mu.Unlock()
	if handle != nil {
		state := handle.Snapshot()
		if err := validateProviderLiveState(state); err != nil {
			return nil, seam.LiveControlTarget{}, nil, err
		}
		if state.ParticipantID != target.Provider.ParticipantID {
			return nil, seam.LiveControlTarget{}, nil, errors.New("live participant replaced")
		}
		target.Provider = cleanProviderLiveState(state)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !v.currentLocked() || a.closing || v.target.ControlGeneration != target.ControlGeneration {
		return nil, seam.LiveControlTarget{}, nil, errLiveSnapshotChanged
	}
	return v, target, handle, nil
}

func cloneLiveControlTarget(target seam.LiveControlTarget) seam.LiveControlTarget {
	// Origin.Endpoint is deliberately excluded from JSON but must remain in the
	// host capability; a JSON round trip would silently erase that provenance.
	if target.Origin.Work != nil {
		work := *target.Origin.Work
		target.Origin.Work = &work
	}
	if target.DAG != nil {
		dag := *target.DAG
		target.DAG = &dag
	}
	if target.Host != nil {
		host := *target.Host
		target.Host = &host
	}
	target.Provider = cleanProviderLiveState(target.Provider)
	return target
}
