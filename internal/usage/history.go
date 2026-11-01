package usage

import (
	"context"
)

// Old receipts are retained evidence, never reconstructed pre-dispatch intent.
// Their final usage blob cannot prove coverage across earlier tool requests.
func (s *Store) ImportHistorical(ctx context.Context) (int, error) {
	// Receipts no longer exist, so there is nothing to import.
	s.log.Debug("usage: historical import skipped", "module", "usage", "decision", "no_receipts_home")
	return 0, nil
}
