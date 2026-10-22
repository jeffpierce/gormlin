package usage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// LinkReceipt shares the conversation transaction; no duplicate usage is copied.
func LinkReceipt(ctx context.Context, tx *ledger.WriteTx, raw json.RawMessage) error {
	var r seam.Receipt
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	changed := false
	for _, id := range r.UsageAttemptIDs {
		v, err := loadView(ctx, tx, id)
		if err != nil {
			return err
		}
		if v.Attribution.OperationID != r.OperationID {
			return errors.New("usage receipt operation mismatch")
		}
		if v.ReceiptID == r.ReceiptID {
			continue
		}
		if v.ReceiptID != "" {
			return errors.New("usage attempt already linked to another receipt")
		}
		v.ReceiptID = r.ReceiptID
		if err = saveView(ctx, tx, v); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		return bump(ctx, tx)
	}
	return nil
}
