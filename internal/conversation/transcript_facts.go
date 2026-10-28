package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A conversation's own facts (who owns it, its title, its head) are "fact"
// lines in its transcript file. The last line for a fact name wins; the
// in-process view is rebuilt from the file when the transcript is first read.
const (
	factRoot  = "root"  // ConversationRoot
	factMeta  = "meta"  // ConversationMeta: title, title source and revision, lineage
	factHead  = "head"  // Head
	factKinds = "fact"
)

// ConversationRoot is the first fact of every conversation.
type ConversationRoot struct {
	StandingAgentID string    `json:"standing_agent_id"`
	CreatedAt       time.Time `json:"created_at"`
}

// ConversationMeta is the title and lineage of a conversation.
type ConversationMeta struct {
	Title          string `json:"title"`
	TitleSource    string `json:"title_source"`
	Revision       int64  `json:"revision"`
	RootID         string `json:"root_conversation_id,omitempty"`
	ParentID       string `json:"parent_conversation_id,omitempty"`
	BranchHeadID   string `json:"branch_head_id,omitempty"`
}

// AppendFact appends one conversation fact line. It is durable when it returns.
func (f *TranscriptFiles) AppendFact(ctx context.Context, conversationID, name string, value any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode conversation fact %q: %w", name, err)
	}
	_, err = f.appendLine(conversationID, transcriptFileLine{EntryID: newUUID(), Kind: factKinds, Fact: name,
		At: time.Now().UTC(), Value: raw})
	if err != nil {
		return fmt.Errorf("append conversation fact %q for %s: %w", name, conversationID, err)
	}
	slog.Default().Debug("conversation fact appended", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "fact", name, "bytes", len(raw))
	return nil
}

// ReadFact decodes the last line of a fact into out. found is false when the
// conversation has never written that fact.
func (f *TranscriptFiles) ReadFact(ctx context.Context, conversationID, name string, out any) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return false, err
	}
	for i := len(state.ordered) - 1; i >= 0; i-- {
		line := state.ordered[i]
		if line.Kind == factKinds && line.Fact == name {
			if err := json.Unmarshal(line.Value, out); err != nil {
				return false, fmt.Errorf("decode conversation fact %q for %s: %w", name, conversationID, err)
			}
			return true, nil
		}
	}
	if raw, ok := factFromLines(conversationID, state.ordered, name); ok {
		if err := json.Unmarshal(raw, out); err != nil {
			return false, fmt.Errorf("decode conversation fact %q for %s from its result lines: %w", name, conversationID, err)
		}
		return true, nil
	}
	return false, nil
}

// Messages returns the committed messages in causal order (generation, user
// before assistant), exactly as their lines were written.
func (f *TranscriptFiles) Messages(ctx context.Context, conversationID string) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Message == nil {
			continue
		}
		m := line.Message
		out = append(out, Message{MessageID: m.MessageID, ConversationID: m.ConversationID, Generation: m.Generation,
			Role: m.Role, OperationID: m.OperationID, Outcome: m.Outcome, CreatedAt: m.CreatedAt,
			Content: append(json.RawMessage(nil), m.Content...), InboxItems: m.InboxItems, AcceptedAt: m.AcceptedAt,
			WorkingTurns: m.WorkingTurns, Provenance: m.Provenance, AgentDefinition: m.AgentDefinition,
			FinalAssistantReport: m.FinalAssistantReport, SentKeyframe: m.SentKeyframe, HostPromptAppends: m.HostPromptAppends})
	}
	return out, nil
}

// transcriptHead is the conversation's current head: the last head fact.
func transcriptHead(ctx context.Context, files *TranscriptFiles, conversationID string) (Head, error) {
	if files == nil {
		return Head{}, errors.New("conversation transcript files are not open")
	}
	var head Head
	found, err := files.ReadFact(ctx, conversationID, factHead, &head)
	if err != nil {
		return Head{}, err
	}
	if !found {
		return Head{}, &NotFoundError{ConversationID: conversationID}
	}
	return head, nil
}

// settledFileSet is the transcript files used by functions that no longer
// receive a ledger; the Store registers its files when it opens them.
func settledFiles(files ...*TranscriptFiles) (*TranscriptFiles, error) {
	for _, f := range files {
		if f != nil {
			return f, nil
		}
	}
	if f := defaultTranscriptFiles(); f != nil {
		return f, nil
	}
	return nil, errors.New("conversation transcript files are not open: call EnableTranscriptFiles or ledger.UseHomes first")
}
