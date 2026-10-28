package conversation

import (
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transcripts written before fact lines existed state their facts on their
// own lines: the owner on every result line (result.standing_agent_id), the
// head on the last result line (result.conversation_head_id) with its
// generation on the matching assistant message line. ReadFact reads the root
// and head facts of such a file from those lines. Nothing is written and
// nothing is assumed: a file whose lines do not state a fact has no such fact.
// Such a file records no title and no lineage, so its meta is its own root
// with no title; that is reported once per file.

type resultLineFacts struct {
	StandingAgentID    string `json:"standing_agent_id"`
	ConversationHeadID string `json:"conversation_head_id"`
}

var lineageUnrecordedReported sync.Map

// factFromLines derives fact name from the file's message and result lines.
func factFromLines(conversationID string, lines []transcriptFileLine, name string) (json.RawMessage, bool) {
	// ReadFact calls this only for a fact the file has no line for, so an old
	// transcript keeps its derived owner after a new turn adds a head line.
	switch name {
	case factRoot:
		for _, line := range lines {
			var r resultLineFacts
			if line.Kind == "result" && json.Unmarshal(line.Result, &r) == nil && r.StandingAgentID != "" {
				raw, err := json.Marshal(ConversationRoot{StandingAgentID: r.StandingAgentID, CreatedAt: lines[0].At})
				return raw, err == nil
			}
		}
	case factHead:
		for i := len(lines) - 1; i >= 0; i-- {
			var r resultLineFacts
			if lines[i].Kind != "result" || json.Unmarshal(lines[i].Result, &r) != nil || r.ConversationHeadID == "" {
				continue
			}
			// The generation is the number of committed message pairs: the
			// highest generation on a message line, 0 when none was committed.
			generation, messageID := int64(0), ""
			for _, m := range lines {
				if m.Kind == "message" && m.Message != nil && m.ConversationGeneration > generation {
					generation = m.ConversationGeneration
				}
			}
			for _, m := range lines {
				if m.Kind == "message" && m.Message != nil && m.Role == "assistant" && m.ConversationGeneration == generation {
					messageID = m.Message.MessageID
				}
			}
			raw, err := json.Marshal(makeHead(conversationID, r.ConversationHeadID, generation, messageID, lines[i].At))
			return raw, err == nil
		}
	case factMeta:
		if _, ok := factFromLines(conversationID, lines, factRoot); !ok {
			return nil, false
		}
		if _, seen := lineageUnrecordedReported.LoadOrStore(conversationID, true); !seen {
			slog.Default().Warn("conversation transcript records no title or lineage; listed untitled as its own root",
				"module", string(seam.ModuleConversation), "conversation_id", conversationID)
		}
		raw, err := json.Marshal(ConversationMeta{RootID: conversationID})
		return raw, err == nil
	}
	return nil, false
}
