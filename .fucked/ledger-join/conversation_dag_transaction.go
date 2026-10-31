package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateWrite only requires a usable store: conversation state is read in
// process.
func (s *Store) validateWrite() error {
	if s == nil {
		return admissionProtocol("store_unavailable", "The conversation store is unavailable.")
	}
	return nil
}
