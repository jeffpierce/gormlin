package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadRoutesLocked reads each standing agent's current conversation from
// settings.json once per process. Revisions restart at 1 each process.
func (h *contextHub) loadRoutesLocked() error {
	if h.routesLoaded {
		return nil
	}
	hs, err := h.homes()
	if err != nil {
		return err
	}
	saved := map[string]string{}
	if _, err = hs.Settings.Read(sectionStandingRoutes, &saved); err != nil {
		return fmt.Errorf("conversation: read standing routes: %w", err)
	}
	for key, conversation := range saved {
		h.routes[key] = &hubRoute{id: seam.OpaqueID("route:" + key), key: seam.OpaqueID(key),
			agent: seam.OpaqueID(key), conversation: seam.OpaqueID(conversation), revision: 1}
	}
	h.routesLoaded = true
	h.log.Info("conversation: standing routes loaded", "module", "conversation", "routes", len(saved))
	return nil
}

// route returns the route for key, or errNotFound when none was set.
func (h *contextHub) route(key string) (hubRoute, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadRoutesLocked(); err != nil {
		return hubRoute{}, err
	}
	r, ok := h.routes[key]
	if !ok {
		return hubRoute{}, errNotFound
	}
	return *r, nil
}

// setRoute points key's standing route at conversation. A new route starts at
// revision 1; a retarget bumps it. Unchanged targets change nothing.
func (h *contextHub) setRoute(ctx context.Context, key string, conversation seam.OpaqueID) (hubRoute, bool, error) {
	var pushed int64 // the list shows which conversation is Main: tell the sidebar once hub.mu is released
	defer func() {
		if pushed != 0 {
			notifyCatalogContext(ctx, pushed)
		}
	}()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadRoutesLocked(); err != nil {
		return hubRoute{}, false, err
	}
	hs, err := h.homes()
	if err != nil {
		return hubRoute{}, false, err
	}
	r, ok := h.routes[key]
	if ok && r.conversation == conversation {
		return *r, false, nil
	}
	previous := ""
	if ok {
		previous = string(r.conversation)
		r.conversation = conversation
		r.revision++
	} else {
		r = &hubRoute{id: seam.OpaqueID("route:" + key), key: seam.OpaqueID(key), agent: seam.OpaqueID(key),
			conversation: conversation, revision: 1}
	}
	saved := make(map[string]string, len(h.routes)+1)
	for k, v := range h.routes {
		saved[k] = string(v.conversation)
	}
	saved[key] = string(conversation)
	if err = hs.Settings.Write(sectionStandingRoutes, saved); err != nil {
		if ok {
			r.conversation, r.revision = seam.OpaqueID(previous), r.revision-1
		}
		return hubRoute{}, false, fmt.Errorf("conversation: persist standing route %q: %w", key, err)
	}
	h.routes[key] = r
	h.catalogRev++
	pushed = h.catalogRev
	h.log.Info("conversation: standing route set", "module", "conversation", "route_key", key,
		"conversation_id", conversation, "previous_conversation_id", previous, "route_revision", r.revision,
		"catalog_revision", h.catalogRev)
	if !ok {
		signalWork(WorkChangeMain)
	}
	return *r, true, nil
}
