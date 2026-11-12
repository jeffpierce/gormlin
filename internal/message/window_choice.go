package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// windowFullSource names which rule decided the full-window answer a
// measurement was resolved under: "conversation", "account", or "none". A
// measurement with no accepted settings behind it says "none".
func windowFullSource(m seam.ContextWindowMeasurement) string {
	if m.WindowFullSource == "" {
		return seam.WindowSourceNone
	}
	return m.WindowFullSource
}

// readWindowChoice is the conversation's own window choice ("" when it has
// not chosen). Admission and the idle meter both read it here and hand it to
// seam.ApplyWindowPolicy, so a conversation has exactly one answer. A store
// that keeps no such choice means the conversation has none.
func (a *Authority) readWindowChoice(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) (string, error) {
	store, ok := a.store.(seam.ConversationWindowChoiceStore)
	if !ok {
		return "", nil
	}
	return store.ReadConversationWindowChoice(ctx, endpoint, conversationID)
}
