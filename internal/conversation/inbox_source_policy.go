package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// InboxSourcePolicy returns a bounded host cause when a pending source item is
// no longer eligible for provider delivery. It runs inside the inbox writer.
type InboxSourcePolicy func(context.Context, *ledger.WriteTx, seam.InboxItem) (string, error)
