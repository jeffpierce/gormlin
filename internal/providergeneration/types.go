package providergeneration

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"log/slog"
	"sync"
	"time"
)

const (
	MaxRoutes           = 256
	MaxRouteCounters    = 4096
	MaxReservations     = 65536
	MaxIDBytes          = 256
	MaxJSONBytes        = 1 << 20
	MaxHistorySnapshots = 65536
	MaxHistoryBytes     = 64 << 20
)

type RouteIdentity struct {
	RouteInstanceID string
	AccountID       string
	RouteTypeID     string
}
type ReservedRoute struct {
	RouteIdentity
	Generation int
}
type Reservation struct {
	AttemptID              string
	ExpectedConfigRevision uint64
	Routes                 []ReservedRoute
	CreatedAt              time.Time
	ReceiptID              string
}

// Store hands out per-route generation numbers. The numbers and reservations
// live in this process only: they fence one run's provider activations and end
// when it exits.
type Store struct {
	log          *slog.Logger
	mu           sync.Mutex
	counters     map[string]routeCounter
	reservations map[string]savedReservation
}

type routeCounter struct {
	accountID, routeTypeID string
	generation             int64
}
type savedReservation struct {
	digest      string
	reservation Reservation
}

func New(_ *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{log: log.With("module", "config", "component", "provider-generation"), counters: map[string]routeCounter{}, reservations: map[string]savedReservation{}}
}
func (r RouteIdentity) clone() RouteIdentity { return r }
func (r ReservedRoute) clone() ReservedRoute { r.RouteIdentity = r.RouteIdentity.clone(); return r }
func (r Reservation) DeepCopy() Reservation {
	out := r
	out.Routes = make([]ReservedRoute, len(r.Routes))
	for i := range r.Routes {
		out.Routes[i] = r.Routes[i].clone()
	}
	return out
}
