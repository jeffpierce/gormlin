package seam

import "context"

type inboxDeliveryDiagnosticOwnerKey struct{}

// WithInboxDeliveryDiagnosticOwner identifies a caller that will report any
// FinishInbox error itself. The store returns the full cause without raising
// a second operator alert for the same write.
func WithInboxDeliveryDiagnosticOwner(ctx context.Context) context.Context {
	return context.WithValue(ctx, inboxDeliveryDiagnosticOwnerKey{}, true)
}

func HasInboxDeliveryDiagnosticOwner(ctx context.Context) bool {
	owned, _ := ctx.Value(inboxDeliveryDiagnosticOwnerKey{}).(bool)
	return owned
}
