package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Settings sections owned by this package (settings.json).
const (
	sectionStandingRoutes = "standing_routes"         // route key -> conversation id
	sectionWorkspaces     = "conversation_workspaces" // conversation id -> path
	sectionWindow         = "conversation_window"     // primary window's saved tabs
)

type hubRoute struct {
	id, key, agent, conversation seam.OpaqueID
	revision                     int64
}

type rolloverBootstrap struct {
	spawnedChild bool
	command      seam.OpaqueID
	content      string
}

// contextHub is the in-process state of the conversation directory: standing
// route revisions, tab presentation, window endpoint bindings, host presence
// leases, context checkpoints and rollover intents. Everything here ends with
// the process; only the standing routes, workspaces and saved window tabs are
// mirrored to settings.json. The package-level instance is bound by NewStore.
type contextHub struct {
	mu        sync.Mutex
	action    sync.Mutex // one catalog action at a time
	dataHomes *homes.Homes
	log       *slog.Logger

	authority *config.Authority

	catalogRev   int64
	routes       map[string]*hubRoute
	routesLoaded bool
	// Last primary-window target observed in settings or committed by a window write.
	primaryWindowActive seam.OpaqueID

	windowEndpoints map[endpointKey]struct{}
	workspaceRev    map[seam.OpaqueID]int64

	presence      map[seam.OpaqueID]seam.AgentPresenceView
	rollovers     map[seam.OpaqueID]*rolloverRecord
	rolloverOrder []seam.OpaqueID
	bootstraps    map[seam.OpaqueID]rolloverBootstrap
}

type endpointKey struct {
	endpoint   seam.OpaqueID
	generation int64
}

var hub = &contextHub{}

// bind attaches the hub to the data root homes. Different homes are a
// different data root: the in-process state starts over.
func (h *contextHub) bind(l *homes.Homes, log *slog.Logger) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dataHomes == l && h.routes != nil {
		return
	}
	h.dataHomes, h.log = l, log
	h.catalogRev = 1
	h.routes, h.routesLoaded = map[string]*hubRoute{}, false
	h.primaryWindowActive = ""
	h.windowEndpoints = map[endpointKey]struct{}{}
	h.workspaceRev = map[seam.OpaqueID]int64{}
	h.presence = map[seam.OpaqueID]seam.AgentPresenceView{}
	h.rollovers = map[seam.OpaqueID]*rolloverRecord{}
	h.rolloverOrder = nil
	h.bootstraps = map[seam.OpaqueID]rolloverBootstrap{}
	if h.log == nil {
		h.log = slog.Default()
	}
	h.log.Info("conversation: context hub bound", "module", "conversation", "catalog_revision", h.catalogRev)
}

// homes returns the data root homes. The homes constructor panics until UseHomes ran;
// that boot-order mistake is reported as the error it is.
func (h *contextHub) homes() (hs *homes.Homes, err error) {
	if h.dataHomes == nil {
		return nil, fmt.Errorf("conversation: context hub is not bound to a data root (NewStore was not called)")
	}
	defer func() {
		if r := recover(); r != nil {
			hs, err = nil, fmt.Errorf("conversation: data root homes unavailable: %v", r)
		}
	}()
	return h.dataHomes, nil
}

// bumpCatalog advances the catalog revision and, once hub.mu is released, tells the sidebar the list moved.
func (h *contextHub) bumpCatalog(ctx context.Context) int64 {
	h.mu.Lock()
	h.catalogRev++
	rev := h.catalogRev
	h.mu.Unlock()
	notifyCatalogContext(ctx, rev)
	return rev
}

func (h *contextHub) catalogRevision() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.catalogRev
}

func (h *contextHub) boundHomes() *homes.Homes {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dataHomes
}

func (h *contextHub) setAuthority(a *config.Authority) {
	h.mu.Lock()
	h.authority = a
	h.mu.Unlock()
}

func (h *contextHub) standingAuthority() *config.Authority {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.authority
}
