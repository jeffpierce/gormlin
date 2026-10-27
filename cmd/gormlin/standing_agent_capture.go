package main

import (
	"context"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsstandingagent "github.com/jeffpierce/gormlin/internal/tools/standingagent"
)

// standingAgentSourceCapture lets the standing_agent tool attach a persona or
// role named by Palace memory. An empty expectedUpdatedAt captures the
// memory's current revision, the same capture Admin's picker makes.
func standingAgentSourceCapture(store *palacestore.Store) toolsstandingagent.CaptureSource {
	if store == nil {
		return nil
	}
	return func(ctx context.Context, database string, memoryID int64, expectedUpdatedAt string) (seam.PalaceInstructionRef, error) {
		if expectedUpdatedAt == "" {
			memory, err := store.ReadMemory(ctx, database, memoryID)
			if err != nil {
				return seam.PalaceInstructionRef{}, err
			}
			expectedUpdatedAt = memory.UpdatedAt
		}
		snapshot, err := store.CaptureInstruction(ctx, seam.PalaceInstructionCapture{Database: database, MemoryID: memoryID, ExpectedUpdatedAt: expectedUpdatedAt})
		if err != nil {
			return seam.PalaceInstructionRef{}, err
		}
		return snapshot.Reference, nil
	}
}
