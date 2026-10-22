package providergeneration

import (
	"github.com/jeffpierce/gormlin/internal/ledger"
	"log/slog"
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
type Store struct {
	ledger *ledger.Ledger
	log    *slog.Logger
}

func New(l *ledger.Ledger, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: l, log: log.With("module", "config", "component", "provider-generation")}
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
