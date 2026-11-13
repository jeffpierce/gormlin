package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const firstWriteDatabaseDescription = "Created by the first memory written to it"

// ensureWritableDatabase creates in.Database when a new memory is saved to a
// name the catalog does not hold (project lead, 2026-11-10: an agent creates a
// database by writing a memory to it). CreateDatabase stays the sole catalog
// writer and words the refusal for an unusable name; a create that loses a
// race to another writer is success. Edits and deletes never create.
func (s *Store) ensureWritableDatabase(ctx context.Context, in seam.PalaceMemoryMutation) error {
	if in.Action != "save" || in.Memory.ID != 0 {
		return nil
	}
	s.mu.Lock()
	_, exists := s.catalog[in.Database]
	s.mu.Unlock()
	if exists {
		return nil
	}
	sum := sha256.Sum256([]byte(in.Database))
	_, err := s.CreateDatabase(ctx, seam.PalaceDatabaseCreate{
		CommandID: "first-write-v1-" + hex.EncodeToString(sum[:]), Name: in.Database, Description: firstWriteDatabaseDescription,
	})
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type == "database_exists" {
		return nil
	}
	return err
}
