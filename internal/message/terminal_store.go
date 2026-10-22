package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) recordTerminal(receipt seam.Receipt, result seam.Result) error {
	if store, ok := a.store.(seam.TerminalResultStore); ok {
		return store.RecordTerminal(context.Background(), receipt, result)
	}
	return a.store.RecordReceipt(context.Background(), receipt)
}
