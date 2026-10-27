package providergeneration

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// CheckReservationTx verifies a caller-held reservation against the one this
// process made. The transaction is unused: reservations are in-process.
func (s *Store) CheckReservationTx(_ context.Context, _ *ledger.WriteTx, expected Reservation) error {
	if s == nil {
		return failure(CodeLedgerRequired)
	}
	s.mu.Lock()
	saved, ok := s.reservations[expected.AttemptID]
	s.mu.Unlock()
	if !ok {
		return failure(CodeReservationMissing)
	}
	if !sameReservation(expected, saved.reservation) {
		return failure(CodeReservationMismatch)
	}
	digest, err := requestDigest(expected.AttemptID, expected.ExpectedConfigRevision, identities(expected.Routes))
	if err != nil || digest != saved.digest {
		return failure(CodeReservationMismatch)
	}
	return nil
}

func sameReservation(expected, saved Reservation) bool {
	if expected.AttemptID != saved.AttemptID ||
		expected.ExpectedConfigRevision != saved.ExpectedConfigRevision ||
		expected.ReceiptID != saved.ReceiptID ||
		!expected.CreatedAt.Equal(saved.CreatedAt) ||
		len(expected.Routes) != len(saved.Routes) {
		return false
	}
	for i := range expected.Routes {
		left, right := expected.Routes[i], saved.Routes[i]
		if left.RouteInstanceID != right.RouteInstanceID ||
			left.AccountID != right.AccountID ||
			left.RouteTypeID != right.RouteTypeID ||
			left.Generation != right.Generation {
			return false
		}
	}
	return true
}
