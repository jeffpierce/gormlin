package message

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The claim map is the host's memory of the compaction commands it already
// decided about: the route the compaction's own turn ran on, the continuation
// turn it started, and whether the turn that asked for the compaction was
// stopped. It is what keeps one command id to one continuation turn, even
// when a later pass finishes the same command again.

// maxControlledContinuations bounds the claim map. A compaction command that
// was claimed long ago cannot be finished again - its rollover record is gone
// once the compaction commits - so the oldest claim is dropped instead of the
// map growing for the life of the process.
const maxControlledContinuations = 128

// controlledContinuation is what the host remembers about one compaction
// command.
type controlledContinuation struct {
	standingAgent seam.OpaqueID
	routeModel    *seam.RouteModelCoordinate
	binding       seam.BindingCoordinate
	operation     seam.OpaqueID // the continuation turn the host started
	claimed       bool          // the continuation turn was claimed
	stopped       bool          // the turn that asked for the compaction was stopped
	claimedAt     time.Time
}

// claimControlledContinuation reserves the one continuation turn of one
// compaction command. It reports whether this call claimed it, and the state
// the command already had. A command whose turn was stopped is never claimed.
func (a *Authority) claimControlledContinuation(command seam.OpaqueID) (controlledContinuation, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.controlledContinuationLocked(command)
	if state.claimed || state.stopped {
		return state, false
	}
	state.claimed = true
	state.claimedAt = time.Now()
	a.controlledContinuations[command] = state
	a.trimControlledContinuationsLocked()
	return state, true
}

// noteControlledContinuationStarted records the operation id of the turn the
// host started.
func (a *Authority) noteControlledContinuationStarted(command, operation seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.controlledContinuationLocked(command)
	state.operation = operation
	a.controlledContinuations[command] = state
}

// noteControlledContinuationStopped records that the turn which asked for
// this compaction was stopped: no turn follows it, not now and not when a
// recovery pass finishes the command later.
func (a *Authority) noteControlledContinuationStopped(command seam.OpaqueID) {
	if command == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.controlledContinuationLocked(command)
	state.stopped = true
	a.controlledContinuations[command] = state
}

// noteControlledCompactionRoute remembers the route the compaction's own turn
// ran on, so a recovery pass that finishes the command later starts the
// continuation turn on that route.
func (a *Authority) noteControlledCompactionRoute(op *opState, command seam.OpaqueID) {
	if op == nil || command == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.controlledContinuationLocked(command)
	state.standingAgent = op.standingAgentID
	state.routeModel = op.routeModel
	state.binding = op.binding
	a.controlledContinuations[command] = state
	a.trimControlledContinuationsLocked()
}

// controlledContinuationState is what the host remembers about one command.
func (a *Authority) controlledContinuationState(command seam.OpaqueID) (controlledContinuation, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, known := a.controlledContinuations[command]
	return state, known
}

// controlledContinuationLocked is the command's state, ready to be changed.
// The caller holds a.mu.
func (a *Authority) controlledContinuationLocked(command seam.OpaqueID) controlledContinuation {
	if a.controlledContinuations == nil {
		a.controlledContinuations = map[seam.OpaqueID]controlledContinuation{}
	}
	state := a.controlledContinuations[command]
	if state.claimedAt.IsZero() {
		state.claimedAt = time.Now()
	}
	return state
}

// releaseControlledContinuation hands the command back when no turn started:
// the attempt failed, so a later pass may try again. A turn that did start is
// never released.
func (a *Authority) releaseControlledContinuation(command seam.OpaqueID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, known := a.controlledContinuations[command]
	if !known {
		return
	}
	state.claimed = false
	a.controlledContinuations[command] = state
}

// trimControlledContinuationsLocked drops the oldest claims until the map is
// within its bound. The caller holds a.mu.
func (a *Authority) trimControlledContinuationsLocked() {
	for len(a.controlledContinuations) > maxControlledContinuations {
		oldest, found := seam.OpaqueID(""), false
		var oldestAt time.Time
		for command, state := range a.controlledContinuations {
			if !found || state.claimedAt.Before(oldestAt) {
				oldest, oldestAt, found = command, state.claimedAt, true
			}
		}
		if !found {
			return
		}
		delete(a.controlledContinuations, oldest)
	}
}
