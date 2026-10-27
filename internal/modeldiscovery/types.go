// Package modeldiscovery owns explicit, lease-pinned model inventory refreshes.
package modeldiscovery

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	RefreshTimeout         = 30 * time.Second
	PersistenceTimeout     = 5 * time.Second
	MaxPayloadBytes        = 8 << 20
	MaxConcurrentRefreshes = 8
)

type Outcome string

const (
	Success     Outcome = "success"
	Failed      Outcome = "failed"
	Unavailable Outcome = "unavailable"
)

type Observation struct {
	ID                    seam.OpaqueID              `json:"observation_id"`
	StartedAt             time.Time                  `json:"started_at"`
	FinishedAt            *time.Time                 `json:"finished_at,omitempty"`
	ConfigurationRevision uint64                     `json:"configuration_revision"`
	Binding               seam.BindingCoordinate     `json:"binding"`
	CredentialReference   seam.CredentialReferenceID `json:"credential_reference"`
	CredentialGeneration  int64                      `json:"credential_generation"`
	Outcome               Outcome                    `json:"outcome"`
	Cause                 string                     `json:"cause"`
	Models                []seam.ProviderModel       `json:"models,omitempty"`
	ModelCount            int                        `json:"model_count"`
	ProviderRequestID     string                     `json:"provider_request_id,omitempty"`
}

// Current is relative to ObservedConfigurationRevision, never a perpetual
// readiness assertion. Refreshing is local activity, not a persisted live flag.
type Snapshot struct {
	RequestedBinding              seam.BindingCoordinate `json:"requested_binding"`
	ObservedConfigurationRevision uint64                 `json:"observed_configuration_revision"`
	Current                       bool                   `json:"current"`
	Refreshing                    bool                   `json:"refreshing"`
	Stale                         bool                   `json:"stale"`
	LatestAttempt                 *Observation           `json:"latest_attempt,omitempty"`
	LastSuccess                   *Observation           `json:"last_success,omitempty"`
}

// Error contains a fixed coordinator cause, never a provider body or credential.
type Error struct{ Cause string }

func (e *Error) Error() string { return "model discovery: " + e.Cause }

type Authority struct {
	db      *ledger.Ledger // unused; wave C removes it
	runtime *providerruntime.Registry
	log     *slog.Logger
	mu      sync.Mutex
	flights map[seam.OpaqueID]flight
	carried map[seam.OpaqueID]carryReceipt
	mem     memory
}

type flight struct {
	ID         seam.OpaqueID
	Binding    seam.BindingCoordinate
	Route      *RouteCoordinate
	Revision   uint64
	Completion *routeFlight
}

// New does not migrate, acquire a lease, or perform network work. Composition
// must create one Authority for its runtime/ledger.
func New(db *ledger.Ledger, runtime *providerruntime.Registry, log *slog.Logger) *Authority {
	if log == nil {
		log = slog.Default()
	}
	return &Authority{db: db, runtime: runtime, log: log, flights: make(map[seam.OpaqueID]flight),
		carried: make(map[seam.OpaqueID]carryReceipt)}
}
