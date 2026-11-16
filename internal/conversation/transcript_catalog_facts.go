package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// catalogFactsMemo is a conversation's list facts as derived from its parsed
// transcript at a line count. Lines are only appended to a parsed transcript
// and a transcript read again from disk is a new state, so facts kept at the
// state's current line count are the facts its lines state.
type catalogFactsMemo struct {
	lines int
	facts conversationFacts
	err   error
}

// catalogTrace counts what one list read did with each transcript.
type catalogTrace struct {
	listed   int // transcript files listed
	loaded   int // transcripts parsed from disk by this read
	computed int // conversations whose facts were derived again
	kept     int // conversations answered from facts kept at the same line count
}

func (t *catalogTrace) note(loaded, kept bool) {
	if t == nil {
		return
	}
	if loaded {
		t.loaded++
	}
	if kept {
		t.kept++
	} else {
		t.computed++
	}
}

// conversationFacts reads one conversation's facts under one transcript lock,
// from the facts kept on its parsed state when its lines have not changed.
func (f *TranscriptFiles) conversationFacts(ctx context.Context, id seam.OpaqueID, trace *catalogTrace) (conversationFacts, error) {
	if err := ctx.Err(); err != nil {
		return conversationFacts{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, open := f.open[string(id)]
	loaded := !open || f.uncertain[string(id)]
	state, _, _, err := f.state(string(id))
	if err != nil {
		return conversationFacts{}, err
	}
	if memo := state.catalog; memo != nil && memo.lines == len(state.ordered) {
		trace.note(loaded, true)
		return copyConversationFacts(memo.facts), memo.err
	}
	facts, err := factsOfState(id, state)
	state.catalog = &catalogFactsMemo{lines: len(state.ordered), facts: facts, err: err}
	trace.note(loaded, false)
	return copyConversationFacts(facts), err
}

func copyConversationFacts(facts conversationFacts) conversationFacts {
	if facts.Parent != nil {
		parent := *facts.Parent
		facts.Parent = &parent
	}
	if facts.BranchHead != nil {
		branchHead := *facts.BranchHead
		facts.BranchHead = &branchHead
	}
	return facts
}

// factsOfState derives a conversation's facts from its parsed transcript: its
// owner, its current head, its title and lineage, and its last turn.
func factsOfState(id seam.OpaqueID, state *transcriptFileState) (conversationFacts, error) {
	var root ConversationRoot
	found, err := readStateFact(string(id), state, factRoot, &root)
	if err != nil {
		return conversationFacts{}, err
	}
	if !found {
		return conversationFacts{}, conversationRootMissing(id)
	}
	var head Head
	found, err = readStateFact(string(id), state, factHead, &head)
	if err != nil {
		return conversationFacts{}, err
	}
	if !found {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	var meta ConversationMeta
	if found, err = readStateFact(string(id), state, factMeta, &meta); err != nil {
		return conversationFacts{}, err
	}
	if !found || meta.RootID == "" {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_meta_missing", "The exact conversation has no saved title or lineage.")
	}
	updated, messages, err := stateActivity(string(id), state)
	if err != nil {
		return conversationFacts{}, err
	}
	if updated.Before(root.CreatedAt) {
		updated = root.CreatedAt
	}
	out := conversationFacts{ConversationID: id, UpdatedAt: updated, MessageCount: messages, StandingAgentID: seam.OpaqueID(root.StandingAgentID),
		HeadID: seam.OpaqueID(head.HeadID), Generation: int(head.Generation), CreatedAt: root.CreatedAt,
		Title: meta.Title, TitleSource: meta.TitleSource, MetadataRevision: meta.Revision, Root: seam.OpaqueID(meta.RootID)}
	if meta.ParentID != "" {
		parent := seam.OpaqueID(meta.ParentID)
		out.Parent = &parent
	}
	if meta.BranchHeadID != "" {
		branchHead := seam.OpaqueID(meta.BranchHeadID)
		out.BranchHead = &branchHead
	}
	return out, nil
}
