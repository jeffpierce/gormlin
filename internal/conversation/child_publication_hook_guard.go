package conversation

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A result has only one publication owner at a time. In particular, a hook
// may reenter publication without waiting for the owner that invoked it.
var childPublicationOwners = struct {
	sync.Mutex
	active map[childPublicationOwnerKey]struct{}
}{active: make(map[childPublicationOwnerKey]struct{})}

type childPublicationOwnerKey struct {
	state  *childState
	result seam.OpaqueID
}

func claimChildPublication(st *childState, result seam.OpaqueID) (func(), error) {
	key := childPublicationOwnerKey{state: st, result: result}
	childPublicationOwners.Lock()
	if _, exists := childPublicationOwners.active[key]; exists || len(childPublicationOwners.active) >= 1024 {
		childPublicationOwners.Unlock()
		return nil, journalError(seam.CodeRouteUnavailable, "child_publication_in_progress", "This child result publication is still in progress; retry.")
	}
	childPublicationOwners.active[key] = struct{}{}
	childPublicationOwners.Unlock()
	return func() {
		childPublicationOwners.Lock()
		delete(childPublicationOwners.active, key)
		childPublicationOwners.Unlock()
	}, nil
}

// Called only with publishMu held. Durable publication/quiet intent and the
// result owner fence remain in place while the callback runs. Reacquisition on
// error or panic preserves the caller's deferred unlock and retry semantics.
func runChildPublicationHook(ctx context.Context, st *childState, hook func(context.Context, seam.ChildResultDisposition) error, disposition seam.ChildResultDisposition) error {
	st.publishMu.Unlock()
	defer st.publishMu.Lock()
	return hook(ctx, disposition)
}
