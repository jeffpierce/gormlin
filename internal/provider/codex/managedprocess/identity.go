package managedprocess

import "context"

type dispatchIdentityKey struct{}

type dispatchIdentity struct {
	operation string
	trace     string
}

func WithDispatchIdentity(ctx context.Context, operationID, traceID string) context.Context {
	return context.WithValue(ctx, dispatchIdentityKey{}, dispatchIdentity{operation: operationID, trace: traceID})
}

func dispatchIdentityFrom(ctx context.Context) dispatchIdentity {
	if ctx == nil {
		return dispatchIdentity{}
	}
	value, _ := ctx.Value(dispatchIdentityKey{}).(dispatchIdentity)
	return value
}
