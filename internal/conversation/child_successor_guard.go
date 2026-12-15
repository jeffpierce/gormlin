package conversation

import (
	"context"
)

// guard holds the child's owner operation and the lifecycle leases of the
// conversations from the child's saved owner through its current successor
// destination. The destination was read when the scope was staged; it is not
// walked again here.
func (scope *childSuccessorScope) guard(ctx context.Context) (func() (func(), error), func(), error) {
	finish, err := scope.store.homes.Jobs.BeginOwnerOperation(ctx, string(scope.origin))
	if err != nil {
		return nil, nil, childScopeUnavailable(err)
	}
	handedOff := false
	defer func() {
		if !handedOff {
			finish()
		}
	}()
	lease, err := scope.store.homes.ConversationLifecycle().Acquire(ctx, scope.ids...)
	if err != nil {
		return nil, nil, err
	}
	check := func() (func(), error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return func() {}, nil
	}
	handedOff = true
	return check, func() { lease.Release(); finish() }, nil
}
