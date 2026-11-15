package jobfiles

import "context"

// matchesKindOperationLocked is used only while the Jobs root mutex is held.
// A live map entry cannot be closed or replaced until that mutex is released.
func (a *BaselineAttempt) matchesKindOperationLocked(op *KindOperation, kind string) bool {
	if a == nil || a.batch == nil || op == nil || kind == "" {
		return false
	}
	r := a.batch.root
	return r != nil && op.root == r && op.key.kind == kind && op.key.id == a.id && !op.closed && r.kindOperations[op.key] == op
}

// TryCommitWithKind joins the exact live kind operation to the original
// baseline and owner lease while retaining the same short Jobs root guard.
// It authorizes only a pure in-memory projection; it does not establish that
// generic writers are fenced.
func (a *BaselineAttempt) TryCommitWithKind(ctx context.Context, op *KindOperation, kind string) (*BaselineCommitGuard, error) {
	guard, err := a.TryCommit(ctx)
	if err != nil {
		return nil, err
	}
	if !a.matchesKindOperationLocked(op, kind) {
		guard.Release()
		return nil, ErrFinalizationChanged
	}
	return guard, nil
}

// TryCommitUncertainWithKind additionally binds the exact original marker and
// pin to the same still-live kind operation. Resolve and cleanup retain their
// existing guarded-projection and out-of-lock contracts.
func (a *BaselineAttempt) TryCommitUncertainWithKind(ctx context.Context, claim *UncertainWrite, op *KindOperation, kind string) (*BaselineUncertainGuard, error) {
	guard, err := a.TryCommitUncertain(ctx, claim)
	if err != nil {
		return nil, err
	}
	if !a.matchesKindOperationLocked(op, kind) {
		guard.Release()
		return nil, ErrFinalizationChanged
	}
	return guard, nil
}
