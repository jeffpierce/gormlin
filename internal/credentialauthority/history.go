package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// HasDurableHistory observes structural existence only, in one read transaction.
// Disabled records and failed attempts still count. No key, source locator,
// fingerprint, subject value, receipt body or credential material is returned.
// Activation receipts and route reservations contain no fingerprint evidence;
// an empty provider bootstrap can legitimately have those records.
func HasDurableHistory(ctx context.Context, db *ledger.Ledger) (bool, error) {
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Close()
	var exists bool
	err = tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM credential_sources) OR
		EXISTS(SELECT 1 FROM credential_references) OR
		EXISTS(SELECT 1 FROM credential_reference_grants) OR
		EXISTS(SELECT 1 FROM credential_generations) OR
		EXISTS(SELECT 1 FROM credential_reference_actions) OR
		EXISTS(SELECT 1 FROM credential_resolution_receipts) OR
		EXISTS(SELECT 1 FROM credential_subject_pins) OR
		EXISTS(SELECT 1 FROM credential_subject_pin_observations)`).Scan(&exists)
	return exists, err
}
