package providerruntime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Registry) Activate(ctx context.Context, expectedRevision uint64, candidate *Candidate, commit CommitFunc) (CommitState, error) {
	ctx = contextOrBackground(ctx)
	if err := r.takeGate(ctx); err != nil {
		return NotCommitted, err
	}
	defer r.releaseGate()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-CLOSED", "registry is closed")
	}
	if r.pending != nil {
		r.mu.Unlock()
		return CommitPending, runtimeError("ERR-RUNTIME-RECONCILING", "Gormlin is checking which provider settings were saved. Try again shortly.")
	}
	if candidate == nil || candidate.registry != r || candidate.state != candidatePrepared {
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-CANDIDATE-STATE", "candidate is not activatable")
	}
	if r.activeRevision != expectedRevision || (expectedRevision != 0 && candidate.revision <= expectedRevision) {
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-REVISION-STALE", "expected revision does not match active state")
	}
	if expectedRevision == 0 && r.activeRevision != 0 {
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-REVISION-STALE", "bootstrap revision is only valid for an empty registry")
	}
	candidate.state = candidateActivating
	proposal := ActivationProposal{
		ExpectedRevision: expectedRevision, NewRevision: candidate.revision,
		PriorRouteKeys: sortedKeys(r.activeResources), NewRouteKeys: sortedKeys(candidate.resources),
		ReceiptID: seam.NewOpaqueID(), At: r.clock(),
	}
	r.mu.Unlock()

	if commit == nil {
		r.mu.Lock()
		candidate.state = candidatePrepared
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-COMMIT-MISSING", "activation commit callback is required")
	}
	state, commitErr := callCommit(ctx, commit, proposal)
	if state != Committed && state != NotCommitted && state != CommitPending {
		state = CommitPending
		if commitErr == nil {
			commitErr = runtimeError("ERR-RUNTIME-COMMIT-PENDING", "commit callback returned an invalid state")
		}
	}

	r.mu.Lock()
	switch state {
	case Committed:
		retire := r.publishLocked(candidate)
		r.mu.Unlock()
		r.enqueueRetire(retire)
		r.log.Info("provider runtime activation committed", "module", "config", "component", "route-runtime", "revision", candidate.revision, "receipt_id", proposal.ReceiptID, "effect", "candidate aborted; the prior configuration stays active")
		return state, commitErr
	case NotCommitted:
		retire := r.abortLocked(candidate)
		r.mu.Unlock()
		r.enqueueRetire(retire)
		if commitErr == nil {
			commitErr = runtimeError("ERR-RUNTIME-COMMIT-REJECTED", "activation was not committed")
		}
		r.log.Warn("provider runtime activation not committed", "module", "config", "component", "route-runtime", "revision", candidate.revision, "receipt_id", proposal.ReceiptID, "effect", "candidate aborted; the prior configuration stays active")
		return state, commitErr
	default:
		candidate.state = candidatePending
		r.pending = &pendingActivation{priorRevision: r.activeRevision, candidate: candidate}
		r.mu.Unlock()
		if commitErr == nil {
			commitErr = runtimeError("ERR-RUNTIME-COMMIT-PENDING", "Gormlin could not confirm which provider settings were saved")
		}
		r.log.Error("provider runtime activation pending reconciliation", "module", "config", "component", "route-runtime", "revision", candidate.revision, "receipt_id", proposal.ReceiptID, "cause_type", commitCauseType(commitErr), "effect", "provider publication blocked until the commit outcome is reconciled")
		return CommitPending, commitErr
	}
}

func (r *Registry) Reconcile(ctx context.Context, observedDurableRevision uint64) (CommitState, error) {
	ctx = contextOrBackground(ctx)
	if err := r.takeGate(ctx); err != nil {
		return CommitPending, err
	}
	defer r.releaseGate()
	r.mu.Lock()
	if r.pending == nil {
		r.mu.Unlock()
		return NotCommitted, runtimeError("ERR-RUNTIME-NO-UNCERTAINTY", "there are no pending provider settings to check")
	}
	pending := r.pending
	candidate := pending.candidate
	if observedDurableRevision != pending.priorRevision && observedDurableRevision != candidate.revision {
		r.mu.Unlock()
		return CommitPending, runtimeError("ERR-RUNTIME-RECONCILE-REVISION", "observed revision matches neither pending side")
	}
	if observedDurableRevision == pending.priorRevision {
		retire := r.abortLocked(candidate)
		r.pending = nil
		r.mu.Unlock()
		r.enqueueRetire(retire)
		r.log.Info("provider runtime uncertainty reconciled to prior", "module", "config", "component", "route-runtime", "revision", pending.priorRevision)
		return NotCommitted, nil
	}
	retire := r.publishLocked(candidate)
	r.pending = nil
	r.mu.Unlock()
	r.enqueueRetire(retire)
	r.log.Info("provider runtime uncertainty reconciled to proposed", "module", "config", "component", "route-runtime", "revision", candidate.revision)
	return Committed, nil
}

func (r *Registry) takeGate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case r.gate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Registry) releaseGate() { <-r.gate }

func (r *Registry) publishLocked(candidate *Candidate) []*resourceState {
	old := r.activeResources
	next := make(map[ResourceKey]*resourceState, len(candidate.resources))
	for key, state := range candidate.resources {
		state.candidatePins--
		state.active = true
		state.status = resourceActive
		next[key] = state
	}
	for key, state := range old {
		if _, keep := next[key]; !keep {
			state.active = false
		}
	}
	candidate.state = candidateConsumed
	delete(r.candidates, candidate)
	r.active = make(map[seam.OpaqueID]PreparedBinding, len(candidate.bindings))
	for id, binding := range candidate.bindings {
		r.active[id] = copyBinding(binding)
	}
	r.activeResources = next
	r.activeUnavailable = copyUnavailable(candidate.unavailable)
	r.raiseRouteChangeLocked()
	r.activeRevision = candidate.revision
	r.pending = nil
	return r.idleListLocked(old)
}

func (r *Registry) abortLocked(candidate *Candidate) []*resourceState {
	if candidate.state == candidateAborted {
		return nil
	}
	candidate.state = candidateAborted
	delete(r.candidates, candidate)
	var retire []*resourceState
	for _, state := range candidate.resources {
		if state.candidatePins > 0 {
			state.candidatePins--
		}
		if r.idleLocked(state) {
			retire = append(retire, state)
		}
	}
	return retire
}

func (r *Registry) idleListLocked(states map[ResourceKey]*resourceState) []*resourceState {
	out := make([]*resourceState, 0)
	for _, state := range states {
		if r.idleLocked(state) {
			out = append(out, state)
		}
	}
	return out
}

func (r *Registry) now() time.Time { return r.clock() }

type commitPanic struct{ panicType string }

func (e *commitPanic) Error() string { return "activation commit callback panicked" }

func callCommit(ctx context.Context, commit CommitFunc, proposal ActivationProposal) (state CommitState, err error) {
	defer func() {
		if value := recover(); value != nil {
			state = CommitPending
			err = &commitPanic{panicType: fmt.Sprintf("%T", value)}
		}
	}()
	return commit(ctx, proposal)
}

func commitCauseType(err error) string {
	var panicErr *commitPanic
	if errors.As(err, &panicErr) && panicErr != nil {
		return panicErr.panicType
	}
	return fmt.Sprintf("%T", err)
}
