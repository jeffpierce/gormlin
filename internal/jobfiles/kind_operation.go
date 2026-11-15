package jobfiles

import (
	"context"
	"errors"
)

type kindOperationKey struct{ kind, id string }

// This separately budgeted limit bounds concurrently retained run operations;
// it does not bound the number of retained runs or use setup recovery slots.
const maxKindOperations = 64
const maxKindControlOperations = 16

var ErrKindOperationCapacity = errors.New("job kind operation capacity is busy; retry admission")
var ErrKindControlCapacity = errors.New("job kind control capacity is busy; retry admission")

// KindOperation is an exact process-local kind/run registration. Its root
// lease remains busy until the registration is closed; a pending original
// attempt must retain both. It is not itself writer enforcement: all mutation
// and pre-effect entry points must join the same policy before it is used as
// an authorization boundary.
type KindOperation struct {
	lease   *RootAuthorityLease
	root    *rootAuthority
	key     kindOperationKey
	control bool
	handoff *KindOperationHandoff // protected by root.mu and lease.mu
	closed  bool                  // protected by lease.mu and root.mu
}

// TryBeginKindOperationInto publishes the exact handle to the caller-owned
// synchronized slot before returning. The caller installs cleanup before
// calling and retains the operation and lease through any uncertain attempt.
func TryBeginKindOperationInto(ctx context.Context, lease *RootAuthorityLease, kind, id string, slot **KindOperation) error {
	_, err := tryBeginKindOperation(ctx, lease, kind, id, false, slot)
	return err
}

// TryBeginKindControlOperationInto reserves separately budgeted control capacity.
// It does not evict an existing operation, including an uncertain attempt.
func TryBeginKindControlOperationInto(ctx context.Context, lease *RootAuthorityLease, kind, id string, slot **KindOperation) error {
	_, err := tryBeginKindOperation(ctx, lease, kind, id, true, slot)
	return err
}

func tryBeginKindOperation(ctx context.Context, lease *RootAuthorityLease, kind, id string, control bool, slot **KindOperation) (operation *KindOperation, err error) {
	if ctx == nil || lease == nil || kind == "" || slot == nil || *slot != nil {
		return nil, errors.New("kind operation requires a context, root lease, kind and empty slot")
	}
	if _, err := path(id); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
		return nil, ErrFinalizationBusy
	}
	defer lease.mu.Unlock()
	if lease.closed || lease.root == nil || lease.generation != lease.root.generation {
		return nil, ErrStoreClosed
	}
	if lease.kindHandoff {
		return nil, ErrFinalizationBusy
	}
	root := lease.root
	if !root.mu.TryLock() {
		return nil, ErrFinalizationBusy
	}
	defer root.mu.Unlock()
	select {
	case <-done:
		canceled = true
		return nil, context.Canceled
	default:
	}
	if _, ok := root.kindProjections[kind]; !ok {
		return nil, ErrFinalizationChanged
	}
	key := kindOperationKey{kind, id}
	if root.kindOperations[key] != nil {
		return nil, ErrFinalizationBusy
	}
	if control && root.kindControlCount >= maxKindControlOperations {
		return nil, ErrKindControlCapacity
	}
	if !control && len(root.kindOperations)-root.kindControlCount >= maxKindOperations {
		return nil, ErrKindOperationCapacity
	}
	if root.kindOperations == nil {
		root.kindOperations = make(map[kindOperationKey]*KindOperation)
	}
	op := &KindOperation{lease: lease, root: root, key: key, control: control}
	published, inserted, counted := false, false, false
	defer func() {
		if !published {
			if counted {
				lease.kindOperations--
			}
			if inserted {
				delete(root.kindOperations, key)
				if control {
					root.kindControlCount--
				}
			}
			*slot = nil
		}
	}()
	*slot = op
	root.kindOperations[key] = op
	if control {
		root.kindControlCount++
	}
	inserted = true
	lease.kindOperations++
	counted = true
	published = true
	return op, nil
}

// TryClose releases this exact registration without waiting. Busy preserves
// it and the root lease for a later retry outside caller locks.
func (op *KindOperation) TryClose() error {
	return op.tryClose(false)
}

func (op *KindOperation) tryClose(fromHandoff bool) error {
	if op == nil || op.lease == nil {
		return nil
	}
	lease := op.lease
	if !lease.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer lease.mu.Unlock()
	if op.closed {
		return nil
	}
	if lease.closed || lease.root != op.root {
		return ErrStoreClosed
	}
	if !op.root.mu.TryLock() {
		return ErrFinalizationBusy
	}
	defer op.root.mu.Unlock()
	if op.root.kindOperations[op.key] != op {
		return ErrFinalizationChanged
	}
	if op.handoff != nil && !fromHandoff {
		return ErrFinalizationBusy
	}
	if op.root.uncertainWrites[op.key.id] != nil {
		return ErrWriteUnconfirmed
	}
	if op.root.activeSidecars[op.key.id] != 0 {
		return ErrFinalizationBusy
	}
	delete(op.root.kindOperations, op.key)
	if op.control {
		op.root.kindControlCount--
	}
	lease.kindOperations--
	op.closed = true
	return nil
}
