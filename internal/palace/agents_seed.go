package palace

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnsureAgentsDatabase prepares the instruction-source database on normal boot.
// An existing catalog entry is verified, never replaced or silently repaired.
func (s *Store) EnsureAgentsDatabase(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("palace: agents database seed has no store")
	}
	s.mu.Lock()
	_, exists := s.catalog["agents"]
	if exists {
		_, err := s.readExistingEngineLocked("agents")
		s.mu.Unlock()
		if err != nil {
			return fmt.Errorf("palace: existing agents database is unavailable: %w", err)
		}
		s.log.Info("palace agents database ready", seam.LogKeyModule, string(seam.ModulePalace),
			"receipt", true, "operation", "ensure_agents_database", "database", "agents", "outcome", "existing")
		return nil
	}
	s.mu.Unlock()
	// Boot housekeeping names itself: host-api, not a standing agent.
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "ensure_agents_database"})
	_, err := s.CreateDatabase(ctx, seam.PalaceDatabaseCreate{
		CommandID: "gormlin.bootstrap.agents.v1", Name: "agents",
		Description: "Agent souls, roles, and definitions",
	})
	if err != nil {
		return fmt.Errorf("palace: seed agents database: %w", err)
	}
	s.log.Info("palace agents database ready", seam.LogKeyModule, string(seam.ModulePalace),
		"receipt", true, "operation", "ensure_agents_database", "database", "agents", "outcome", "created")
	return nil
}
