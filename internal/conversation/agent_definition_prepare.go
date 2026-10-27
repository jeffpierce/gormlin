package conversation

import (
	"context"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) prepareAgentDefinition(ctx context.Context, revision uint64, id seam.OpaqueID) (*config.PreparedStandingAgent, error) {
	if s.standingAuthority == nil {
		return nil, nil // No Palace composition installed.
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

// activeConfigTx reads the active configuration through the installed
// authority. Without one there is no configuration to read.
func activeConfigTx(ctx context.Context, _ *ledger.WriteTx) (config.Snapshot, error) {
	authority := hub.standingAuthority()
	if authority == nil {
		return config.Snapshot{}, errors.New("conversation: no configuration authority is installed (SetStandingAgentAuthority was not called)")
	}
	return authority.Read(ctx)
}

// rootCandidatesTx lists an agent's lineage-free roots from the transcripts.
func rootCandidatesTx(ctx context.Context, _ *ledger.WriteTx, id seam.OpaqueID) ([]seam.OpaqueID, error) {
	all, err := listConversationFacts(ctx)
	if err != nil {
		return nil, err
	}
	var ids []seam.OpaqueID
	for _, f := range all {
		if f.StandingAgentID == id && f.Root == f.ConversationID && f.Parent == nil {
			ids = append(ids, f.ConversationID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}
