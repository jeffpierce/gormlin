package anthropic

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type logIdentityKey struct{}

type logIdentity struct{ operationID, traceID seam.OpaqueID }

// withLogIdentity lets the shared SSE codec stamp its lines (refusals, dropped
// thinking, error events) with the dispatching operation and trace.
func withLogIdentity(ctx context.Context, operationID, traceID seam.OpaqueID) context.Context {
	return context.WithValue(ctx, logIdentityKey{}, logIdentity{operationID, traceID})
}

func logIdentityFromContext(ctx context.Context) (seam.OpaqueID, seam.OpaqueID) {
	if identity, ok := ctx.Value(logIdentityKey{}).(logIdentity); ok {
		return identity.operationID, identity.traceID
	}
	return "", ""
}
