package conversation

import (
	"context"
	"errors"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) prepareAgentDefinition(ctx context.Context, revision uint64, id seam.OpaqueID) (*config.PreparedStandingAgent, error) {
	if s.standingAuthority == nil {
		return nil, nil // No Palace composition installed.
	}
	return s.standingAuthority.PrepareStandingAgent(ctx, revision, id)
}

// verifyAgentDefinition hands back the definition the caller prepared. A
// caller that brought none has it read now, at the revision it names.
func (s *Store) verifyAgentDefinition(ctx context.Context, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	if s.standingAuthority == nil {
		return config.ResolveStandingAgentWithoutAuthority(ctx, revision, id)
	}
	if prepared == nil {
		s.log.Info("conversation: agent definition read at use", "module", "conversation", "standing_agent_id", id,
			"config_revision", revision, "decision", "prepare_now", "cause", "definition_not_prepared_by_caller")
		var err error
		if prepared, err = s.standingAuthority.PrepareStandingAgent(ctx, revision, id); err != nil {
			return nil, err
		}
	}
	return s.standingAuthority.VerifyPreparedStandingAgent(ctx, prepared)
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

// activeConfig reads the active configuration through the installed
// authority. Without one there is no configuration to read.
func activeConfig(ctx context.Context) (config.Snapshot, error) {
	authority := hub.standingAuthority()
	if authority == nil {
		return config.Snapshot{}, errors.New("conversation: no configuration authority is installed (SetStandingAgentAuthority was not called)")
	}
	return authority.Read(ctx)
}

// rootCandidates lists an agent's lineage-free roots from the transcripts.
func rootCandidates(ctx context.Context, id seam.OpaqueID) ([]seam.OpaqueID, error) {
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

// agentDisplayName is the name the operator gave a standing agent, read from
// its current definition, for text that names the agent to the operator.
func (s *Store) agentDisplayName(ctx context.Context, id seam.OpaqueID) (string, error) {
	revision, prepared, err := s.prepareCurrentAgentDefinition(ctx, id)
	if err != nil {
		return "", err
	}
	definition, err := s.verifyAgentDefinition(ctx, revision, id, prepared)
	if err != nil {
		return "", err
	}
	if definition == nil || definition.DisplayName == "" {
		return string(id), nil
	}
	return definition.DisplayName, nil
}
