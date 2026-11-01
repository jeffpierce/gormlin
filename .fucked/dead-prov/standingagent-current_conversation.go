package standingagent

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/settingsfile"
)

// Section is the "standing_agents" section of settings.json. This package
// owns it: each standing agent's current conversation, by agent id.
const Section = "standing_agents"

type settingsSection struct {
	CurrentConversation map[string]string `json:"current_conversation,omitempty"`
}

// CurrentConversation returns the conversation the agent is working in, or
// "" when none has been chosen.
func CurrentConversation(f *settingsfile.File, agentID string) (string, error) {
	var sec settingsSection
	if _, err := f.Read(Section, &sec); err != nil {
		return "", fmt.Errorf("standingagent: read %s settings: %w", Section, err)
	}
	return sec.CurrentConversation[agentID], nil
}

// SetCurrentConversation records the agent's current conversation; an empty
// id clears it.
func SetCurrentConversation(f *settingsfile.File, agentID, conversationID string) error {
	var sec settingsSection
	if _, err := f.Read(Section, &sec); err != nil {
		return fmt.Errorf("standingagent: read %s settings: %w", Section, err)
	}
	if sec.CurrentConversation == nil {
		sec.CurrentConversation = map[string]string{}
	}
	if conversationID == "" {
		delete(sec.CurrentConversation, agentID)
	} else {
		sec.CurrentConversation[agentID] = conversationID
	}
	if err := f.Write(Section, sec); err != nil {
		return fmt.Errorf("standingagent: write %s settings: %w", Section, err)
	}
	slog.Info("standing agent current conversation set", "module", "standingagent", "agent_id", agentID, "conversation_id", conversationID)
	return nil
}
