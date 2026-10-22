package providergeneration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"math"
	"sort"
	"time"
)

type reservationWire struct {
	AttemptID              string          `json:"attempt_id"`
	ExpectedConfigRevision uint64          `json:"expected_config_revision"`
	Routes                 []ReservedRoute `json:"routes"`
	CreatedAt              time.Time       `json:"created_at"`
	ReceiptID              string          `json:"receipt_id"`
}

func (s *Store) Reserve(ctx context.Context, attemptID string, expected uint64, routes []RouteIdentity) (Reservation, error) {
	if s == nil || s.ledger == nil {
		return Reservation{}, failure(CodeLedgerRequired)
	}
	if err := validateRequest(attemptID, expected, routes); err != nil {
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
	digest, err := requestDigest(attemptID, expected, ordered)
	if err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	defer tx.Rollback()

	var savedDigest, savedJSON string
	err = tx.QueryRow(ctx, "SELECT request_digest,reservation_json FROM provider_generation_reservations WHERE attempt_id=?", attemptID).Scan(&savedDigest, &savedJSON)
	if err == nil {
		if savedDigest != digest {
			return Reservation{}, failure(CodeAttemptConflict)
		}
		reservation, decodeErr := decodeReservation(savedJSON)
		if decodeErr != nil {
			return Reservation{}, decodeErr
		}
		return reservation.DeepCopy(), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Reservation{}, failure(CodeStorage)
	}

	var active int64
	if err := tx.QueryRow(ctx, "SELECT revision FROM configuration_active WHERE singleton=1").Scan(&active); err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	if active <= 0 || uint64(active) != expected {
		return Reservation{}, failure(CodeStaleRevision)
	}

	var reservationCount int
	if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM provider_generation_reservations").Scan(&reservationCount); err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	s.log.Debug("provider generation history read", "attempt_id", attemptID, "reservation_count", reservationCount)

	history, err := historicalRoutes(ctx, tx)
	if err != nil {
		return Reservation{}, err
	}
	counters, err := counterRows(ctx, tx)
	if err != nil {
		return Reservation{}, err
	}
	if err := mergeHistory(history, counters); err != nil {
		return Reservation{}, err
	}

	created := time.Now().UTC()
	reserved := Reservation{AttemptID: attemptID, ExpectedConfigRevision: expected, CreatedAt: created, ReceiptID: string(seam.NewOpaqueID()), Routes: make([]ReservedRoute, len(ordered))}
	for i, route := range ordered {
		entry, exists := history[route.RouteInstanceID]
		if exists && entry.identityKnown && (entry.accountID != route.AccountID || entry.routeTypeID != route.RouteTypeID) {
			return Reservation{}, failure(CodeIdentityConflict)
		}
		generation := entry.maxGeneration
		if generation >= math.MaxInt64 {
			return Reservation{}, failure(CodeOverflow)
		}
		generation++
		if uint64(generation) > uint64(^uint(0)>>1) {
			return Reservation{}, failure(CodeOverflow)
		}
		reserved.Routes[i] = ReservedRoute{RouteIdentity: route, Generation: int(generation)}
		history[route.RouteInstanceID] = historyEntry{accountID: route.AccountID, routeTypeID: route.RouteTypeID, identityKnown: true, maxGeneration: generation}
	}
	raw, err := json.Marshal(reservationWire{AttemptID: reserved.AttemptID, ExpectedConfigRevision: reserved.ExpectedConfigRevision, Routes: reserved.Routes, CreatedAt: reserved.CreatedAt, ReceiptID: reserved.ReceiptID})
	if err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	for _, route := range reserved.Routes {
		_, err = tx.Exec(ctx, "INSERT INTO provider_generation_counters(route_instance_id,account_id,route_type_id,generation,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(route_instance_id) DO UPDATE SET account_id=excluded.account_id,route_type_id=excluded.route_type_id,generation=excluded.generation,updated_at=excluded.updated_at", route.RouteInstanceID, route.AccountID, route.RouteTypeID, route.Generation, created.Format(time.RFC3339Nano))
		if err != nil {
			return Reservation{}, failure(CodeStorage)
		}
	}
	_, err = tx.Exec(ctx, "INSERT INTO provider_generation_reservations(attempt_id,request_digest,expected_config_revision,reservation_json,receipt_id,created_at) VALUES(?,?,?,?,?,?)", reserved.AttemptID, digest, int64(reserved.ExpectedConfigRevision), string(raw), reserved.ReceiptID, created.Format(time.RFC3339Nano))
	if err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	if err = tx.Commit(); err != nil {
		return Reservation{}, failure(CodeUncertain)
	}
	s.log.Info("provider generation reservation committed", "receipt_id", reserved.ReceiptID, "attempt_id", reserved.AttemptID, "expected_revision", reserved.ExpectedConfigRevision, "route_count", len(reserved.Routes), "outcome", "committed")
	return reserved.DeepCopy(), nil
}

func (s *Store) Read(ctx context.Context, attemptID string) (Reservation, bool, error) {
	if s == nil || s.ledger == nil {
		return Reservation{}, false, failure(CodeLedgerRequired)
	}
	if len(attemptID) == 0 || len(attemptID) > MaxIDBytes {
		return Reservation{}, false, failure(CodeAttemptInvalid)
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Reservation{}, false, failure(CodeStorage)
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, "SELECT reservation_json FROM provider_generation_reservations WHERE attempt_id=?", attemptID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Reservation{}, false, nil
	}
	if err != nil {
		return Reservation{}, false, failure(CodeStorage)
	}
	reservation, err := decodeReservation(raw)
	if err != nil {
		return Reservation{}, false, err
	}
	return reservation, true, nil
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

func requestDigest(attemptID string, revision uint64, routes []RouteIdentity) (string, error) {
	raw, err := json.Marshal(struct {
		AttemptID string          `json:"attempt_id"`
		Revision  uint64          `json:"expected_config_revision"`
		Routes    []RouteIdentity `json:"routes"`
	}{attemptID, revision, routes})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func decodeReservation(raw string) (Reservation, error) {
	if len(raw) == 0 {
		return Reservation{}, failure(CodeStorage)
	}
	var wire reservationWire
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	if err := validateRequest(wire.AttemptID, wire.ExpectedConfigRevision, identities(wire.Routes)); err != nil {
		return Reservation{}, failure(CodeStorage)
	}
	if wire.ReceiptID == "" || len(wire.ReceiptID) > MaxIDBytes || wire.CreatedAt.IsZero() {
		return Reservation{}, failure(CodeStorage)
	}
	seen := make(map[string]bool, len(wire.Routes))
	for _, route := range wire.Routes {
		if route.Generation <= 0 || seen[route.RouteInstanceID] {
			return Reservation{}, failure(CodeStorage)
		}
		seen[route.RouteInstanceID] = true
	}
	return Reservation{AttemptID: wire.AttemptID, ExpectedConfigRevision: wire.ExpectedConfigRevision, Routes: append([]ReservedRoute(nil), wire.Routes...), CreatedAt: wire.CreatedAt, ReceiptID: wire.ReceiptID}, nil
}

func identities(routes []ReservedRoute) []RouteIdentity {
	out := make([]RouteIdentity, len(routes))
	for i, route := range routes {
		out[i] = route.RouteIdentity
	}
	return out
}
