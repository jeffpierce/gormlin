package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// moveRoutesOff starts a new conversation for every agent whose current (Main)
// conversation is id and makes it that agent's Main, so an archive or delete
// leaves no route naming a conversation outside the catalog. The prime agent's
// new Main is titled "Main" as on a first boot; another agent's takes its
// display name. Both get their real title from their first exchange. Caller
// holds hub.action. It returns the agents whose Main moved.
func (s *Store) moveRoutesOff(ctx context.Context, id seam.OpaqueID, action string) ([]string, error) {
	agents, err := hub.agentsRoutedTo(id)
	if err != nil {
		return nil, err
	}
	moved := make([]string, 0, len(agents))
	for _, agent := range agents {
		title := "Main"
		if agent != StandingAgentID {
			// The name is only the placeholder until the first exchange titles it;
			// an agent whose definition cannot be read still gets its new Main.
			if title, err = s.agentDisplayName(ctx, seam.OpaqueID(agent)); err != nil {
				s.log.Info("conversation: new Main titled without the agent's name", "module", "conversation",
					"standing_agent_id", agent, "cause", err.Error())
				title = "New conversation"
			}
		}
		root, err := createRootWithTitleSource(ctx, seam.OpaqueID(agent), title, "pending")
		if err != nil {
			return moved, err
		}
		if _, _, err = hub.setRoute(ctx, agent, root.ConversationID); err != nil {
			return moved, err
		}
		s.log.Info("conversation: Main moved to a new conversation", "module", "conversation", "receipt", true,
			"standing_agent_id", agent, "from_conversation_id", id, "conversation_id", root.ConversationID,
			"decision", "start_new_main", "cause", "current_conversation_"+action)
		moved = append(moved, agent)
	}
	if len(moved) > 0 {
		hub.bumpCatalog(ctx)
	}
	return moved, nil
}
