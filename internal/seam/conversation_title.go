package seam

import "context"

// PendingConversationTitleWriter optionally derives a pending title from a
// later host-owned input such as an accepted goal objective. Implementations
// own principal and conversation validation as well as the catalog write.
type PendingConversationTitleWriter interface {
	DerivePendingConversationTitle(context.Context, OpaqueID, ConversationCoordinate, Content) (bool, error)
}
