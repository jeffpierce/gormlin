package conversation

import (
	"context"
	"time"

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
	listed    int // transcript files listed
	loaded    int // transcripts parsed from disk by this read
	computed  int // conversations whose facts were derived again
	kept      int // conversations answered from facts kept at the same line count
	summaries int // conversations answered from their saved summary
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

// catalogOf is the state's list facts, derived again only when lines were
// appended since. The caller holds the transcript lock or owns the state.
func (s *transcriptFileState) catalogOf(id seam.OpaqueID) (conversationFacts, error) {
	if memo := s.catalog; memo != nil && memo.lines == len(s.ordered) {
		return copyConversationFacts(memo.facts), memo.err
	}
	facts, err := factsOfState(id, s)
	s.catalog = &catalogFactsMemo{lines: len(s.ordered), facts: facts, err: err}
	return copyConversationFacts(facts), err
}

// conversationFacts loads the compact catalog section of a qualified cut.
func (f *TranscriptFiles) conversationFacts(ctx context.Context, id seam.OpaqueID, trace *catalogTrace) (conversationFacts, error) {
	var facts conversationFacts
	err := withIndexedFactRead(ctx, f, string(id), "catalog_facts", "", 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		var err error
		facts, err = catalog.facts(id)
		return err
	})
	if err != nil {
		return conversationFacts{}, err
	}
	if facts.ConversationID == "" {
		return conversationFacts{}, conversationRootMissing(id)
	}
	if trace != nil {
		trace.summaries++
	}
	return facts, nil
}

// The bulk catalog already has the indexed facts from summaries. Keep this
// entry point until the join switches it to read the compact catalog directly.
func (*TranscriptFiles) openFacts(_ seam.OpaqueID, _ *catalogTrace) (conversationFacts, bool, error) {
	return conversationFacts{}, false, nil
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
	found, err := readFoldedFact(string(id), state, factRoot, &root)
	if err != nil {
		return conversationFacts{}, err
	}
	if !found {
		return conversationFacts{}, conversationRootMissing(id)
	}
	var head Head
	found, err = readFoldedFact(string(id), state, factHead, &head)
	if err != nil {
		return conversationFacts{}, err
	}
	if !found {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	var meta ConversationMeta
	if found, err = readFoldedFact(string(id), state, factMeta, &meta); err != nil {
		return conversationFacts{}, err
	}
	if !found || meta.RootID == "" {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_meta_missing", "The exact conversation has no saved title or lineage.")
	}
	updated, messages, err := stateActivity(string(id), state)
	if err != nil {
		return conversationFacts{}, err
	}
	return projectCatalogFacts(id, root, head, meta, updated, messages), nil
}

func projectCatalogFacts(id seam.OpaqueID, root ConversationRoot, head Head, meta ConversationMeta, updated time.Time, messages int) conversationFacts {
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
	return out
}
