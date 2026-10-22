package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) prepareAgentDefinition(ctx context.Context, revision uint64, id seam.OpaqueID) (*config.PreparedStandingAgent, error) {
	if s.standingAuthority == nil {
		return nil, nil // Legacy test stores have no Palace composition.
	}
	return s.standingAuthority.PrepareStandingAgent(ctx, revision, id)
}

func (s *Store) verifyAgentDefinitionTx(ctx context.Context, tx *ledger.WriteTx, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	if s.standingAuthority == nil {
		return config.ResolveStandingAgentTx(ctx, tx, revision, id)
	}
	if prepared == nil {
		return nil, catalogError(seam.CodeAgentUnavailable, "agent_definition_not_prepared", "The standing-agent definition was not prepared before admission.")
	}
	return s.standingAuthority.VerifyPreparedStandingAgentTx(ctx, tx, prepared)
}

func (s *Store) prepareCurrentAgentDefinition(ctx context.Context, id seam.OpaqueID) (uint64, *config.PreparedStandingAgent, error) {
	if s.standingAuthority == nil {
		return 0, nil, nil
	}
	snapshot, err := s.standingAuthority.Read(ctx)
	if err != nil {
		return 0, nil, err
	}
	prepared, err := s.standingAuthority.PrepareStandingAgent(ctx, snapshot.Revision, id)
	return snapshot.Revision, prepared, err
}
