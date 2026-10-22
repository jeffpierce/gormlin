package conversation

import (
	"context"
	"database/sql"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// operationAcceptedAtTx returns the original admission timestamp. Dispatch
// intents are the authoritative accepted boundary. Legacy terminal rows with
// no dispatch intent retain any prior timestamp; only rows with neither source
// fall back to the terminal write time.
func operationAcceptedAtTx(ctx context.Context, tx *ledger.WriteTx, operationID, terminalAt string) (string, error) {
	var acceptedAt string
	err := tx.QueryRow(ctx, `SELECT accepted_at FROM dispatch_intents WHERE operation_id=?`, operationID).Scan(&acceptedAt)
	if err == nil {
		return acceptedAt, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	err = tx.QueryRow(ctx, `SELECT accepted_at FROM operations WHERE operation_id=?`, operationID).Scan(&acceptedAt)
	if err == nil {
		return acceptedAt, nil
	}
	if err != sql.ErrNoRows {
		return "", err
	}
	return terminalAt, nil
}
