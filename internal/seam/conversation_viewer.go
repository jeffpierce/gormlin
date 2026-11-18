package seam

import "context"

// ConversationViewerStore binds a fresh page endpoint to process-local tabs.
// It never reads or replaces the durable primary desktop window.
type ConversationViewerStore interface {
	BindViewerConversationWindow(context.Context, SurfaceEndpoint) (WindowConversationState, error)
}
