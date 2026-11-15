package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type freshWorkCandidate struct{ origin, operation seam.OpaqueID }
type freshWorkCandidateKey struct{}

// A candidate identifies the actual mint but does not itself authorize work.
func armFreshWorkOrigin(ctx context.Context, origin, operation seam.OpaqueID) context.Context {
	candidate := &freshWorkCandidate{origin: origin, operation: operation}
	work.mu.Lock()
	work.freshCandidates[origin] = candidate
	delete(work.freshOrigins, origin)
	work.mu.Unlock()
	return context.WithValue(ctx, freshWorkCandidateKey{}, candidate)
}

func disarmFreshWorkOrigin(ctx context.Context, origin seam.OpaqueID) {
	candidate, _ := ctx.Value(freshWorkCandidateKey{}).(*freshWorkCandidate)
	work.mu.Lock()
	if candidate != nil && work.freshCandidates[origin] == candidate {
		delete(work.freshCandidates, origin)
	}
	work.mu.Unlock()
}

// Only successful owner-qualified child admission can consume its own still
// valid candidate. An independent restore invalidates it atomically.
func markFreshWorkOrigin(ctx context.Context, origin seam.OpaqueID) {
	candidate, _ := ctx.Value(freshWorkCandidateKey{}).(*freshWorkCandidate)
	work.mu.Lock()
	defer work.mu.Unlock()
	entry, ok := work.origins[origin]
	if candidate != nil && work.freshCandidates[origin] == candidate && candidate.origin == origin && ok && entry.origin.kind == "child" && entry.origin.operationID == candidate.operation && candidate.operation != "" {
		work.freshOrigins[origin] = candidate.operation
		delete(work.freshCandidates, origin)
	}
}

// The fresh owner's own restore carries the token; every independent restore
// invalidates both the candidate and any already-published fresh marker.
func qualifyFreshWorkOriginRestore(ctx context.Context, origin seam.OpaqueID) {
	candidate, _ := ctx.Value(freshWorkCandidateKey{}).(*freshWorkCandidate)
	work.mu.Lock()
	if candidate == nil || work.freshCandidates[origin] != candidate {
		delete(work.freshCandidates, origin)
		delete(work.freshOrigins, origin)
	}
	work.mu.Unlock()
}

func forgetFreshWorkOrigin(origin seam.OpaqueID) {
	work.mu.Lock()
	delete(work.freshOrigins, origin)
	delete(work.freshCandidates, origin)
	work.mu.Unlock()
}

// A plan is fresh only when the host minted and retained this exact command
// for the successfully admitted fresh origin in the current process.
// Caller holds work.mu so an independent restore cannot invalidate the marker
// between this check and the short transcript-epoch qualification.
func (w *WorkDispatch) isFreshHostPlanLocked(requested []byte) bool {
	entry, ok := work.origins[w.command.WorkOriginID]
	if !ok || entry.producer != w.producer.identity || work.freshOrigins[w.command.WorkOriginID] != entry.origin.operationID ||
		work.freshOrigins[w.command.WorkOriginID] == "" || work.planCommands[w.command.CommandID] != w.command.WorkOriginID {
		return false
	}
	for _, plan := range work.plans[w.command.WorkOriginID] {
		if plan.CommandID == w.command.CommandID {
			retained, err := json.Marshal(plan)
			return err == nil && string(retained) == string(requested)
		}
	}
	return false
}
