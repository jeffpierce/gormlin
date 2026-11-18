package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) BindViewerConversationWindow(ctx context.Context, endpoint seam.SurfaceEndpoint) (state seam.WindowConversationState, err error) {
	defer func() { s.logWindowResult("viewer_bind", endpoint, state, err) }()
	live.mu.Lock()
	defer live.mu.Unlock()
	if _, err = selectionForEndpointLocked(ctx, endpoint); err != nil {
		return state, err
	}
	if live.primaryWindowEndpoint == endpoint.EndpointID {
		return state, windowBindingError("The endpoint is already bound to the primary desktop window.")
	}
	saved := live.endpoints[endpoint.EndpointID]
	if saved.viewerWindow == nil {
		saved.viewerWindow = &windowEntry{WindowID: string(seam.NewOpaqueID()), Tabs: []string{}}
	}
	return projectWindowState(*saved.viewerWindow), nil
}

// clearEndpointWindowLocked releases navigation only after attachment closure
// succeeds. The caller holds live.mu; the durable desktop slot is untouched.
func clearEndpointWindowLocked(endpointID seam.OpaqueID, saved *liveEndpoint) {
	saved.viewerWindow = nil
	delete(live.selections, endpointID)
	if live.primaryWindowEndpoint == endpointID {
		live.primaryWindowEndpoint = ""
	}
}

func windowBindingError(message string) error {
	return catalogError(seam.CodeAttachmentStale, "window_endpoint_unbound_or_mismatched", message)
}

// Lock order is hub.mu then live.mu. Both remain held through window I/O so
// endpoint closure and durable tab preference updates cannot race this route.
func windowForEndpointLocked(ctx context.Context, endpoint seam.SurfaceEndpoint) (windowEntry, error) {
	if _, err := selectionForEndpointLocked(ctx, endpoint); err != nil {
		return windowEntry{}, err
	}
	if saved := live.endpoints[endpoint.EndpointID]; saved.viewerWindow != nil {
		return *saved.viewerWindow, nil
	}
	if live.primaryWindowEndpoint != endpoint.EndpointID {
		return windowEntry{}, windowBindingError("The endpoint has no bound conversation window.")
	}
	entry, found, err := hub.windowLocked()
	if err == nil && !found {
		err = windowBindingError("The bound primary window has no saved state.")
	}
	return entry, err
}

func writeEndpointWindowLocked(endpoint seam.SurfaceEndpoint, entry windowEntry) error {
	if live.primaryWindowEndpoint == endpoint.EndpointID {
		return hub.writeWindowLocked(entry)
	}
	live.endpoints[endpoint.EndpointID].viewerWindow = &entry
	return nil
}

func (s *Store) logWindowResult(action string, endpoint seam.SurfaceEndpoint, state seam.WindowConversationState, err error) {
	if err != nil {
		s.log.Warn("conversation window refused", "module", "conversation", "action", action,
			"endpoint_id", endpoint.EndpointID, "cause", err.Error())
		return
	}
	s.log.Debug("conversation window observed", "module", "conversation", "action", action,
		"endpoint_id", endpoint.EndpointID, "window_id", state.WindowID, "revision", state.Revision, "tabs", len(state.Tabs))
}

var _ seam.ConversationViewerStore = (*Store)(nil)
