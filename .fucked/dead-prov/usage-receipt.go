package usage

import (
	"context"
	"encoding/json"
)

// LinkReceipt is kept for its callers. Receipts are no longer a home and a
// usage line does not carry one, so there is nothing to link.
func LinkReceipt(_ context.Context, _ json.RawMessage) error { return nil }
