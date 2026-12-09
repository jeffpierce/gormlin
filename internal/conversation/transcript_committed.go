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

// projectCommitted projects every line at once (transcript_committed_fold.go).
func projectCommitted(conversationID string, lines []transcriptFileLine) (committedTranscript, error) {
	fold := newCommittedFold(conversationID)
	for _, line := range lines {
		if err := fold.add(line); err != nil {
			return fold.p, err
		}
	}
	return fold.p, nil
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

// committedSnapshot is the committed head and messages, each message a copy
// the caller owns and may change.
func (f *TranscriptFiles) committedSnapshot(ctx context.Context, conversationID string) (Head, []Message, error) {
	return f.committedMessages(ctx, conversationID, true, "committed_snapshot")
}

// committedView is committedSnapshot for a reader that only reads: its
// messages share their content, inbox items and other parts with the parsed
// transcript, which only ever appends lines, so nothing is copied. The caller
// must not change any part of them. The hydrate reply uses it: it encodes the
// messages and drops them.
func (f *TranscriptFiles) committedView(ctx context.Context, conversationID string) (Head, []Message, error) {
	return f.committedMessages(ctx, conversationID, false, "hydrate")
}

// committedViewFor is committedView for a reader that is not an open chat; site
// names it in the parse log (transcript_parse_log.go).
func (f *TranscriptFiles) committedViewFor(ctx context.Context, conversationID, site string) (Head, []Message, error) {
	return f.committedMessages(ctx, conversationID, false, site)
}

func (f *TranscriptFiles) committedMessages(ctx context.Context, conversationID string, detach bool, site string) (Head, []Message, error) {
	head, messages, _, err := f.committedMessagesAfter(ctx, conversationID, detach, site, 0)
	return head, messages, err
}

// committedMessagesAfter is committedMessages without the messages a saved
// summary covers: floor > 0 keeps the generations above it plus the newest
// generation at or below it (keptFloorGeneration), and copies only those, so
// the conversation lock is held for the turns a request uses, not for a copy
// of the whole transcript. total is the number of committed messages.
func (f *TranscriptFiles) committedMessagesAfter(ctx context.Context, conversationID string, detach bool, site string, floor int64) (Head, []Message, int, error) {
	if err := ctx.Err(); err != nil {
		return Head{}, nil, 0, err
	}
	head, messages, total, err := f.indexedMessagesAfter(ctx, conversationID, site, floor)
	if !committedIndexUnwired(err) {
		return head, messages, total, err
	}
	return f.legacyCommittedMessagesAfter(ctx, conversationID, detach, site, floor, 0, "")
}

func (f *TranscriptFiles) legacyCommittedMessagesAfter(ctx context.Context, conversationID string, detach bool, site string, floor, through int64, headID string) (Head, []Message, int, error) {
	defer f.lockConv(conversationID, site)()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return Head{}, nil, 0, err
	}
	fold := state.committedOf(conversationID)
	if fold.err != nil {
		return Head{}, nil, 0, fold.err
	}
	p := fold.p
	if len(p.heads) == 0 {
		return Head{}, nil, 0, &NotFoundError{ConversationID: conversationID}
	}
	if headID != "" && p.heads[len(p.heads)-1].HeadID != headID {
		return Head{}, nil, 0, &transcriptIndexError{Cause: transcriptIndexSnapshotChanged}
	}
	var messages []Message // nil, not empty, for a conversation with no messages
	keep := keptFloorGeneration(p.lines, floor)
	if len(p.lines) > 0 {
		messages = make([]Message, 0, keptLineCount(p.lines, floor, keep))
	}
	for _, line := range p.lines {
		if floor > 0 && line.Message.Generation <= floor && line.Message.Generation != keep {
			continue
		}
		if through > 0 && line.Message.Generation > through {
			break
		}
		if !detach {
			messages = append(messages, sharedMessage(line.Message))
			continue
		}
		m, err := detachedMessage(line.Message)
		if err != nil {
			return Head{}, nil, 0, err
		}
		messages = append(messages, m)
	}
	return p.heads[len(p.heads)-1], messages, len(p.lines), nil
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
	return sharedMessage(&copy), nil
}

// sharedMessage is the message of a transcript line with its parts shared.
func sharedMessage(m *TranscriptFileMessage) Message {
	return Message{MessageID: m.MessageID, ConversationID: m.ConversationID, Generation: m.Generation,
		Role: m.Role, OperationID: m.OperationID, Outcome: m.Outcome, CreatedAt: m.CreatedAt,
		Content: m.Content, InboxItems: m.InboxItems, AcceptedAt: m.AcceptedAt,
		WorkingTurns: m.WorkingTurns, Provenance: m.Provenance, AgentDefinition: m.AgentDefinition,
		FinalAssistantReport: m.FinalAssistantReport, SentKeyframe: m.SentKeyframe, HostPromptAppends: m.HostPromptAppends}
}
