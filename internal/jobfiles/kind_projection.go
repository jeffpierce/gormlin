package jobfiles

import (
	"context"
	"errors"
)

// TryJoinKindProjection joins a process-local holder for one kind and exact
// Jobs root generation. The caller must retain lease for every use of the
// returned holder and release it outside its own locks. The holder itself
// must not retain a root lease: that would prevent the generation from being
// retired. A losing candidate remains the caller's responsibility. No
// constructor or callback is invoked.
//
// This only establishes holder identity. It does not establish a complete
// inventory, exclude writers, or authorize an effect or projection update.
func TryJoinKindProjection(ctx context.Context, lease *RootAuthorityLease, kind string, candidate any) (projection any, installed bool, err error) {
	if ctx == nil || lease == nil || kind == "" || candidate == nil {
		return nil, false, errors.New("kind projection requires a context, root lease, kind and candidate")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	done := ctx.Done()
	canceled := false
	defer func() {
		if canceled {
			err = ctx.Err()
			if err == nil {
				err = context.Canceled
			}
		}
	}()
	if !lease.mu.TryLock() {
		return nil, false, ErrFinalizationBusy
	}
	defer lease.mu.Unlock()
	if lease.closed || lease.root == nil || lease.generation != lease.root.generation {
		return nil, false, ErrStoreClosed
	}
	root := lease.root
	if !root.mu.TryLock() {
		return nil, false, ErrFinalizationBusy
	}
	defer root.mu.Unlock()
	select {
	case <-done:
		canceled = true
		return nil, false, context.Canceled
	default:
	}
	if existing, ok := root.kindProjections[kind]; ok {
		return existing, false, nil
	}
	if root.kindProjections == nil {
		root.kindProjections = make(map[string]any)
	}
	root.kindProjections[kind] = candidate
	return candidate, true, nil
}
