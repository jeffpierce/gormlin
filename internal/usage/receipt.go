package usage

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// LinkReceipt is kept for its callers. Receipts are no longer a home and a
// usage line does not carry one, so there is nothing to link.
func LinkReceipt(_ context.Context, _ *ledger.WriteTx, _ json.RawMessage) error { return nil }
