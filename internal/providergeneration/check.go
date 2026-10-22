package providergeneration

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// CheckReservationTx verifies a caller-held reservation against the complete
// durable row inside the caller's write transaction. It neither commits nor
// reads outside that transaction.
func (s *Store) CheckReservationTx(ctx context.Context, tx *ledger.WriteTx, expected Reservation) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.ledger == nil {
		return failure(CodeLedgerRequired)
	}
	if tx == nil {
		return failure(CodeTransaction)
	}
	if !tx.BelongsTo(s.ledger) {
		return failure(CodeLedgerMismatch)
	}
	var savedDigest, savedJSON string
	err := tx.QueryRow(ctx, "SELECT request_digest,reservation_json FROM provider_generation_reservations WHERE attempt_id=?", expected.AttemptID).Scan(&savedDigest, &savedJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return failure(CodeReservationMissing)
	}
	if err != nil {
		return failure(CodeStorage)
	}
	saved, err := decodeReservation(savedJSON)
	if err != nil {
		return err
	}
	if !sameReservation(expected, saved) {
		return failure(CodeReservationMismatch)
	}
	digest, err := requestDigest(expected.AttemptID, expected.ExpectedConfigRevision, identities(expected.Routes))
	if err != nil || digest != savedDigest {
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
