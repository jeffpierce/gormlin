package conversation

import (
	"context"
	"encoding/json"
	"fmt"
)

// This is a projection of the transcript, never another durable authority.
// Bodies are prepared lines. A matching result commits them. Historical copied
// histories (including rollover bootstrap) instead carry an exact head fact.
type committedTranscript struct {
	lines   []transcriptFileLine
	heads   []Head
	entries map[string]bool
}

// Index only preceding body lines so a later append cannot retroactively make
// an earlier terminal result commit a different input.
type transcriptBodyIndex struct {
	assistants  map[string][]transcriptFileLine
	users       map[int64][]transcriptFileLine
	byMessageID map[string][]transcriptFileLine
}

type commitCoordinates struct {
	ConversationID string `json:"conversation_id"`
	OperationID    string `json:"operation_id"`
	HeadID         string `json:"conversation_head_id"`
	Generation     *int64 `json:"conversation_generation"`
	MessageID      string `json:"message_id"`
}

func projectCommitted(conversationID string, lines []transcriptFileLine) (committedTranscript, error) {
	p := committedTranscript{entries: map[string]bool{}}
	bodies := transcriptBodyIndex{assistants: map[string][]transcriptFileLine{}, users: map[int64][]transcriptFileLine{}, byMessageID: map[string][]transcriptFileLine{}}
	for _, line := range lines {
		switch {
		case line.Kind == "message":
			if line.Role == "assistant" {
				bodies.assistants[line.OperationID] = append(bodies.assistants[line.OperationID], line)
				bodies.byMessageID[line.Message.MessageID] = append(bodies.byMessageID[line.Message.MessageID], line)
			} else {
				bodies.users[line.ConversationGeneration] = append(bodies.users[line.ConversationGeneration], line)
			}
		case line.Kind == "result":
			var r commitCoordinates
			if err := json.Unmarshal(line.Result, &r); err != nil {
				return p, fmt.Errorf("decode result %s commit coordinates: %w", line.EntryID, err)
			}
			if r.ConversationID != "" && r.ConversationID != conversationID || r.OperationID != "" && r.OperationID != line.OperationID {
				return p, fmt.Errorf("result %s has conflicting operation or conversation coordinates", line.EntryID)
			}
			if r.HeadID == "" {
				continue
			} // historical terminal-only observation
			if r.Generation != nil && line.ConversationGeneration != 0 && *r.Generation != line.ConversationGeneration {
				return p, fmt.Errorf("result %s has conflicting generation coordinates", line.EntryID)
			}
			if r.Generation == nil && line.ConversationGeneration != 0 {
				generation := line.ConversationGeneration
				r.Generation = &generation
			}
			pair, found, err := resultPair(bodies, line, r)
			if err != nil {
				return p, err
			}
			if found {
				head := makeHead(conversationID, r.HeadID, pair[1].ConversationGeneration, pair[1].Message.MessageID, line.At)
				if err := p.addPair(head, pair); err != nil {
					return p, err
				}
			} else if len(p.heads) == 0 && (r.Generation == nil || *r.Generation == 0) {
				p.heads = append(p.heads, makeHead(conversationID, r.HeadID, 0, "", line.At))
			} else if r.Generation != nil && *r.Generation > p.generation() {
				return p, fmt.Errorf("result %s advances to generation %d without its exact message pair", line.EntryID, *r.Generation)
			}
		case line.Kind == factKinds && line.Fact == factHead:
			var head Head
			if err := json.Unmarshal(line.Value, &head); err != nil {
				return p, err
			}
			if head.ConversationID != conversationID || head.HeadID == "" || head.Generation < 0 {
				return p, fmt.Errorf("invalid conversation head fact %s", line.EntryID)
			}
			if head.Generation == 0 {
				if len(p.heads) == 0 {
					p.heads = append(p.heads, head)
				}
				continue
			}
			// Result-derived heads win even when the trailing head fact was never
			// written. An old fact must not move a freshly committed head backward.
			if head.Generation <= p.generation() {
				continue
			}
			pair, found, err := headPair(bodies, head)
			if err != nil {
				return p, err
			}
			if !found {
				return p, fmt.Errorf("head %s lacks its exact retained pair", head.HeadID)
			}
			if err := p.addPair(head, pair); err != nil {
				return p, err
			}
		}
	}
	return p, nil
}

func (p committedTranscript) generation() int64 {
	if len(p.heads) == 0 {
		return 0
	}
	return p.heads[len(p.heads)-1].Generation
}

func (p *committedTranscript) addPair(head Head, pair [2]transcriptFileLine) error {
	if head.Generation <= p.generation() {
		if p.entries[pair[0].EntryID] && p.entries[pair[1].EntryID] {
			return nil
		}
		return fmt.Errorf("conversation generation %d has conflicting committed pairs", head.Generation)
	}
	if head.Generation != p.generation()+1 {
		return fmt.Errorf("conversation committed generation jumps from %d to %d", p.generation(), head.Generation)
	}
	p.heads = append(p.heads, head)
	p.lines = append(p.lines, pair[0], pair[1])
	p.entries[pair[0].EntryID], p.entries[pair[1].EntryID] = true, true
	return nil
}

func resultPair(bodies transcriptBodyIndex, result transcriptFileLine, r commitCoordinates) ([2]transcriptFileLine, bool, error) {
	var assistant *transcriptFileLine
	candidates := bodies.assistants[result.OperationID]
	for i := range candidates {
		b := &candidates[i]
		if b.Role != "assistant" || b.OperationID != result.OperationID {
			continue
		}
		if r.Generation != nil && b.ConversationGeneration != *r.Generation {
			continue
		}
		if assistant != nil {
			return [2]transcriptFileLine{}, false, fmt.Errorf("result %s has ambiguous assistant evidence", result.EntryID)
		}
		assistant = b
	}
	if assistant == nil {
		return [2]transcriptFileLine{}, false, nil
	}
	pair, found, err := pairForAssistant(bodies, *assistant)
	if err == nil && found && r.MessageID != "" && r.MessageID != pair[0].Message.MessageID {
		return pair, false, fmt.Errorf("result %s names a different accepted message", result.EntryID)
	}
	if !found && err == nil {
		err = fmt.Errorf("result %s has an assistant but no exact user message", result.EntryID)
	}
	return pair, found, err
}

func headPair(bodies transcriptBodyIndex, head Head) ([2]transcriptFileLine, bool, error) {
	for _, b := range bodies.byMessageID[head.MessageID] {
		if b.Role == "assistant" && b.ConversationGeneration == head.Generation && b.Message.MessageID == head.MessageID {
			pair, found, err := pairForAssistant(bodies, b)
			if err != nil || !found {
				return pair, found, err
			}
			// Branch/rollover copies have no operation. Before result commits were
			// mandatory, recovery adoption wrote generation/role-keyed bodies and
			// this exact head fact, with no result. Preserve that affirmative proof.
			// New operation-keyed bodies can ONLY be published by their result.
			if b.OperationID != "" {
				for _, line := range pair {
					if line.EntryID != messageEntryID(head.ConversationID, head.Generation, line.Role) {
						return pair, false, fmt.Errorf("head %s cannot commit prepared operation bodies without a result", head.HeadID)
					}
				}
			}
			return pair, true, nil
		}
	}
	return [2]transcriptFileLine{}, false, nil
}

func pairForAssistant(bodies transcriptBodyIndex, assistant transcriptFileLine) ([2]transcriptFileLine, bool, error) {
	pair := [2]transcriptFileLine{{}, assistant}
	found := false
	hasExact := false
	for _, b := range bodies.users[assistant.ConversationGeneration] {
		if b.Role == "user" && b.ConversationGeneration == assistant.ConversationGeneration && b.OperationID == assistant.OperationID {
			hasExact = true
		}
	}
	for _, b := range bodies.users[assistant.ConversationGeneration] {
		if b.Role != "user" || b.ConversationGeneration != assistant.ConversationGeneration {
			continue
		}
		// Older files omitted the user operation; only an unambiguous user at
		// the matching assistant generation may supply that legacy evidence.
		if b.OperationID != assistant.OperationID && b.OperationID != "" {
			continue
		}
		if hasExact && b.OperationID != assistant.OperationID {
			continue
		}
		if found {
			return pair, false, fmt.Errorf("generation %d has ambiguous accepted input", assistant.ConversationGeneration)
		}
		pair[0], found = b, true
	}
	return pair, found, nil
}

func (f *TranscriptFiles) committedSnapshot(ctx context.Context, conversationID string) (Head, []Message, error) {
	if err := ctx.Err(); err != nil {
		return Head{}, nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return Head{}, nil, err
	}
	p, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return Head{}, nil, err
	}
	if len(p.heads) == 0 {
		return Head{}, nil, &NotFoundError{ConversationID: conversationID}
	}
	var messages []Message
	for _, line := range p.lines {
		m, err := detachedMessage(line.Message)
		if err != nil {
			return Head{}, nil, err
		}
		messages = append(messages, m)
	}
	return p.heads[len(p.heads)-1], messages, nil
}

func detachedMessage(m *TranscriptFileMessage) (Message, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return Message{}, err
	}
	var copy TranscriptFileMessage
	if err := json.Unmarshal(raw, &copy); err != nil {
		return Message{}, err
	}
	return Message{MessageID: copy.MessageID, ConversationID: copy.ConversationID, Generation: copy.Generation,
		Role: copy.Role, OperationID: copy.OperationID, Outcome: copy.Outcome, CreatedAt: copy.CreatedAt,
		Content: copy.Content, InboxItems: copy.InboxItems, AcceptedAt: copy.AcceptedAt,
		WorkingTurns: copy.WorkingTurns, Provenance: copy.Provenance, AgentDefinition: copy.AgentDefinition,
		FinalAssistantReport: copy.FinalAssistantReport, SentKeyframe: copy.SentKeyframe, HostPromptAppends: copy.HostPromptAppends}, nil
}
