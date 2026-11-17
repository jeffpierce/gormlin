// Package modeldiscovery owns explicit, lease-pinned model inventory refreshes.
package modeldiscovery

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

const (
	RefreshTimeout         = 30 * time.Second
	PersistenceTimeout     = 5 * time.Second
	MaxPayloadBytes        = 8 << 20
	MaxConcurrentRefreshes = 8
)

// The outcome, observation and snapshot wire types live in seam
// (seam/provider_models_wire.go) so the generated TypeScript layer shares them.
type (
	Outcome     = seam.ModelOutcome
	Observation = seam.ModelObservation
	Snapshot    = seam.ModelSnapshot
)

const (
	Success     = seam.ModelOutcomeSuccess
	Failed      = seam.ModelOutcomeFailed
	Unavailable = seam.ModelOutcomeUnavailable
)

// Error contains a fixed coordinator cause, never a provider body or credential.
type Error struct{ Cause string }

func (e *Error) Error() string { return "model discovery: " + e.Cause }

type Authority struct {
	homes   *homes.Homes
	runtime *providerruntime.Registry
	log     *slog.Logger
	mu      sync.Mutex
	flights map[seam.OpaqueID]flight
	mem     memory
	// inventory raises SubscribeInventory's signals (inventory_changes.go).
	inventory statewatch.Hub
}

type flight struct {
	ID         seam.OpaqueID
	Binding    seam.BindingCoordinate
	Route      *RouteCoordinate
	Revision   uint64
	Completion *routeFlight
}

// New does not migrate, acquire a lease, or perform network work. Composition
// must create one Authority for its runtime.
func New(h *homes.Homes, runtime *providerruntime.Registry, log *slog.Logger) *Authority {
	if log == nil {
		log = slog.Default()
	}
	return &Authority{homes: h, runtime: runtime, log: log, flights: make(map[seam.OpaqueID]flight)}
}
