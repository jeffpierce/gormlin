package conversation

import (
	"context"
	"encoding/json"
	"fmt"
)

// referenceProjectCommitted is projectCommitted as it was written before the
// committed projection became a fold (transcript_committed_fold.go): one loop
// over all the lines. It is kept here, unchanged, as the independent
// reference the fold is tested against; nothing else uses it.
func referenceProjectCommitted(conversationID string, lines []transcriptFileLine) (committedTranscript, error) {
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

// referenceTranscript is what loadTranscript returned before the fold was
// reused: the reference projection, each message copied through
// detachedMessage, the root fact's owner.
func referenceTranscript(ctx context.Context, files *TranscriptFiles, id string, lines []transcriptFileLine) (Transcript, error) {
	p, err := referenceProjectCommitted(id, lines)
	if err != nil {
		return Transcript{}, err
	}
	if len(p.heads) == 0 {
		return Transcript{}, &NotFoundError{ConversationID: id}
	}
	var messages []Message
	for _, line := range p.lines {
		m, err := detachedMessage(line.Message)
		if err != nil {
			return Transcript{}, err
		}
		messages = append(messages, m)
	}
	var root ConversationRoot
	if _, err := files.ReadFact(ctx, id, factRoot, &root); err != nil {
		return Transcript{}, err
	}
	head := p.heads[len(p.heads)-1]
	return Transcript{ConversationID: id, StandingAgentID: root.StandingAgentID, HeadID: head.HeadID, Generation: head.Generation, Messages: messages}, nil
}

