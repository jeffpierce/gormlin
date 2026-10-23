package conversation

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func transcriptToSeam(t Transcript) (seam.Transcript, error) {
	out := seam.Transcript{
		Entries:      make([]seam.TranscriptEntry, 0),
		Continuation: t.Continuation,
		Recovery:     t.Recovery,
		Conversation: seam.Conversation{
			ConversationID:  seam.OpaqueID(t.ConversationID),
			HeadID:          seam.OpaqueID(t.HeadID),
			Generation:      int(t.Generation),
			StandingAgentID: seam.OpaqueID(t.StandingAgentID),
		},
	}
	entryByGeneration := make(map[int64]int)
	for _, m := range t.Messages {
		content, err := decodeContent(m)
		if err != nil {
			return seam.Transcript{}, err
		}
		tools.AddToolSummaries(&content)
		workingTurns := m.WorkingTurns
		if workingTurns != nil {
			for i := range workingTurns.Turns {
				tools.AddToolSummaries(&workingTurns.Turns[i].Content)
			}
		}
		switch m.Role {
		case "user":
			out.Entries = append(out.Entries, seam.TranscriptEntry{
				ConversationGeneration: int(m.Generation),
				MessageID:              seam.OpaqueID(m.MessageID),
				MessageGeneration:      seam.FirstMessageGeneration,
				Input:                  content,
				InboxItems:             m.InboxItems,
				WorkingTurns:           workingTurns,
				Outcome:                seam.OutcomeCompleted,
				CreatedAt:              m.CreatedAt,
				Provenance:             m.Provenance,
				AgentDefinition:        m.AgentDefinition,
			})
			entryByGeneration[m.Generation] = len(out.Entries) - 1
		case "assistant":
			if idx, ok := entryByGeneration[m.Generation]; ok {
				response := content
				out.Entries[idx].Response = &response
				out.Entries[idx].OperationID = seam.OpaqueID(m.OperationID)
				out.Entries[idx].SentKeyframe = cloneSentKeyframe(m.SentKeyframe)
				out.Entries[idx].HostPromptAppends = append([]seam.HostPromptAppend(nil), m.HostPromptAppends...)
				out.Entries[idx].AcceptedAt = m.AcceptedAt
				out.Entries[idx].FinalAssistantReport = cloneAssistantReportReference(m.FinalAssistantReport)
				if m.Outcome != "" {
					out.Entries[idx].Outcome = m.Outcome
					out.Entries[idx].PartialCommitted = m.Outcome != seam.OutcomeCompleted
				}
				continue
			}
			// An assistant row without a user row at its generation is not a
			// shape this package writes; surface it instead of guessing.
			return seam.Transcript{}, fmt.Errorf(
				"conversation: assistant message %q at generation %d has no user message", m.MessageID, m.Generation)
		default:
			return seam.Transcript{}, fmt.Errorf(
				"conversation: message %q has unknown role %q", m.MessageID, m.Role)
		}
	}
	return out, nil
}

func cloneSentKeyframe(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
