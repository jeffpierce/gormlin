package providergeneration

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"math"
	"sort"
	"time"
)

func (s *Store) Reserve(ctx context.Context, attemptID string, expected uint64, routes []RouteIdentity) (Reservation, error) {
	if s == nil {
		return Reservation{}, failure(CodeStoreRequired)
	}
	if err := validateRequest(attemptID, expected, routes); err != nil {
		s.log.Warn("provider generation reservation rejected", "attempt_id", attemptID, "cause", err.Error(), "effect", "attempt not reserved")
		return Reservation{}, err
	}
	ordered := append([]RouteIdentity(nil), routes...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].RouteInstanceID != ordered[j].RouteInstanceID {
			return ordered[i].RouteInstanceID < ordered[j].RouteInstanceID
		}
		if ordered[i].AccountID != ordered[j].AccountID {
			return ordered[i].AccountID < ordered[j].AccountID
		}
		return ordered[i].RouteTypeID < ordered[j].RouteTypeID
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if saved, ok := s.reservations[attemptID]; ok {
		return saved.reservation.DeepCopy(), nil
	}
	if len(s.reservations) >= MaxReservations {
		return Reservation{}, failure(CodeCapacity)
	}
	created := time.Now().UTC()
	reserved := Reservation{AttemptID: attemptID, ExpectedConfigRevision: expected, CreatedAt: created, ReceiptID: string(seam.NewOpaqueID()), Routes: make([]ReservedRoute, len(ordered))}
	next := make(map[string]routeCounter, len(ordered))
	for i, route := range ordered {
		entry, exists := s.counters[route.RouteInstanceID]
		if exists && (entry.accountID != route.AccountID || entry.routeTypeID != route.RouteTypeID) {
			s.log.Error("provider generation identity conflict", "attempt_id", attemptID, "route_instance_id", route.RouteInstanceID, "cause", CodeIdentityConflict, "effect", "attempt not reserved")
			return Reservation{}, failure(CodeIdentityConflict)
		}
		generation := entry.generation
		if generation >= math.MaxInt64 || uint64(generation+1) > uint64(^uint(0)>>1) {
			return Reservation{}, failure(CodeOverflow)
		}
		generation++
		reserved.Routes[i] = ReservedRoute{RouteIdentity: route, Generation: int(generation)}
		next[route.RouteInstanceID] = routeCounter{accountID: route.AccountID, routeTypeID: route.RouteTypeID, generation: generation}
	}
	for id, counter := range next {
		s.counters[id] = counter
	}
	s.reservations[attemptID] = savedReservation{reservation: reserved.DeepCopy()}
	s.log.Info("provider generation reservation made", "attempt_id", reserved.AttemptID, "receipt_id", reserved.ReceiptID, "expected_revision", reserved.ExpectedConfigRevision, "route_count", len(reserved.Routes), "outcome", "reserved")
	return reserved.DeepCopy(), nil
}

func (s *Store) Read(ctx context.Context, attemptID string) (Reservation, bool, error) {
	if s == nil {
		return Reservation{}, false, failure(CodeStoreRequired)
	}
	if len(attemptID) == 0 || len(attemptID) > MaxIDBytes {
		return Reservation{}, false, failure(CodeAttemptInvalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	saved, ok := s.reservations[attemptID]
	if !ok {
		return Reservation{}, false, nil
	}
	return saved.reservation.DeepCopy(), true, nil
}

func validateRequest(attemptID string, revision uint64, routes []RouteIdentity) error {
	if len(attemptID) == 0 || len(attemptID) > MaxIDBytes {
		return failure(CodeAttemptInvalid)
	}
	if revision == 0 || revision > math.MaxInt64 {
		return failure(CodeRevisionInvalid)
	}
	if len(routes) == 0 {
		return failure(CodeRoutesInvalid)
	}
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		if len(route.RouteInstanceID) == 0 || len(route.RouteInstanceID) > MaxIDBytes || len(route.AccountID) == 0 || len(route.AccountID) > MaxIDBytes || len(route.RouteTypeID) == 0 || len(route.RouteTypeID) > MaxIDBytes {
			return failure(CodeRoutesInvalid)
		}
		if seen[route.RouteInstanceID] {
			return failure(CodeRoutesInvalid)
		}
		seen[route.RouteInstanceID] = true
	}
	return nil
}

// Release ends attempt bookkeeping, not a route's lifetime. Counters remain
// monotonic even after failed attempts and retired resources.
func (s *Store) Release(attemptID, outcome string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.reservations[attemptID]; !exists {
		return
	}
	delete(s.reservations, attemptID)
	s.log.Info("provider generation reservation released", "attempt_id", attemptID,
		"outcome", outcome, "outstanding_reservations", len(s.reservations))
}
