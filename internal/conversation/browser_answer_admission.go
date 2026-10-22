package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BrowserAnswerDispatch is the durable admission snapshot used by Browser
// answer metadata. The dispatch journal is the admission authority; the
// operations table is created only when a result reaches a terminal receipt.
type BrowserAnswerDispatch struct {
	Accepted seam.Accepted
}

// ReadBrowserAnswerDispatch reads accepted provenance and dispatch presence in
// the caller's ledger snapshot. found=false means no durable dispatch journal
// row exists (legacy terminal operation rows are handled by the caller), while
// a found row may still be queued, held, or uncertain and must remain
// recoverable by the caller.
func ReadBrowserAnswerDispatch(ctx context.Context, q *ledger.ReadTx, operationID seam.OpaqueID) (BrowserAnswerDispatch, bool, error) {
	var out BrowserAnswerDispatch
	var present int
	if err := q.QueryRow(ctx, `SELECT 1 FROM dispatch_intents WHERE operation_id=?`, string(operationID)).Scan(&present); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, false, nil
		}
		return out, false, err
	}
	accepted, _, err := readAcceptedDispatch(ctx, q, operationID)
	if err != nil {
		return out, true, err
	}
	out = BrowserAnswerDispatch{Accepted: accepted}
	return out, true, nil
}
