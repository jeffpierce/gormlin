package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// transcriptIndexCatalog is both the compact catalog page and the resumable
// catalog fold. Head and activity come from the committed fold at the same cut.
type transcriptIndexCatalog struct {
	FirstAt      time.Time
	LegacyOwner  string
	Root         *ConversationRoot
	RootError    *summaryFactsError
	Meta         *ConversationMeta
	MetaError    *summaryFactsError
	Head         *Head
	HasBaseHead  bool
	HeadRefusal  *transcriptIndexFoldRefusal
	LastTurn     time.Time
	MessageCount int
}

// apply receives the committed metadata after the writer applies this line.
// It returns true when the catalog root needs publishing. A new committed head
// also publishes the head at indexedHeadKey(head.Generation).
func (c *transcriptIndexCatalog) apply(complete transcriptIndexCompleteLine, head *Head, refusal *transcriptIndexFoldRefusal, lastTurn time.Time, count int) bool {
	line := complete.Line
	changed := complete.Position.Ordinal == 1
	if changed {
		c.FirstAt = line.At
	}
	switch {
	case line.Kind == factKinds && line.Fact == factRoot:
		c.Root, c.RootError = decodeCatalogFact[ConversationRoot](line)
		changed = true
	case line.Kind == factKinds && line.Fact == factMeta:
		c.Meta, c.MetaError = decodeCatalogFact[ConversationMeta](line)
		changed = true
	case c.LegacyOwner == "" && line.Kind == "result":
		var result resultLineFacts
		if json.Unmarshal(line.Result, &result) == nil && result.StandingAgentID != "" {
			c.LegacyOwner = result.StandingAgentID
			changed = true
		}
	}
	if head != nil && (c.Head == nil || *head != *c.Head) {
		saved := *head
		c.Head = &saved
		c.HasBaseHead = c.HasBaseHead || head.Generation == 0
		changed = true
	}
	if c.HeadRefusal == nil && refusal != nil {
		saved := *refusal
		c.HeadRefusal = &saved
		changed = true
	}
	if !c.LastTurn.Equal(lastTurn) || c.MessageCount != count {
		c.LastTurn, c.MessageCount = lastTurn, count
		changed = true
	}
	return changed
}

func decodeCatalogFact[T any](line transcriptFileLine) (*T, *summaryFactsError) {
	var value T
	if err := json.Unmarshal(line.Value, &value); err != nil {
		return nil, factsErrorOf(fmt.Errorf("decode conversation fact %q for %s: %w", line.Fact, line.ConversationID, err))
	}
	return &value, nil
}

func (c transcriptIndexCatalog) root() (*ConversationRoot, error) {
	if c.RootError != nil {
		return nil, catalogFactDecodeError(c.RootError)
	}
	if c.Root != nil || c.LegacyOwner == "" {
		return c.Root, nil
	}
	return &ConversationRoot{StandingAgentID: c.LegacyOwner, CreatedAt: c.FirstAt}, nil
}

func (c transcriptIndexCatalog) meta(id string) (*ConversationMeta, error) {
	if c.MetaError != nil {
		return nil, catalogFactDecodeError(c.MetaError)
	}
	if c.Meta != nil || c.LegacyOwner == "" {
		return c.Meta, nil
	}
	return &ConversationMeta{RootID: id}, nil
}

func catalogFactDecodeError(e *summaryFactsError) error {
	return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: e.err()}
}

func (c transcriptIndexCatalog) committedError() error {
	if c.HeadRefusal == nil {
		return nil
	}
	return &transcriptIndexError{Cause: c.HeadRefusal.Cause,
		Err: fmt.Errorf("committed projection refused at ordinal %d", c.HeadRefusal.Ordinal)}
}

func (c transcriptIndexCatalog) facts(id seam.OpaqueID) (conversationFacts, error) {
	root, err := c.root()
	if err != nil {
		return conversationFacts{}, err
	}
	if root == nil {
		return conversationFacts{}, conversationRootMissing(id)
	}
	if err := c.committedError(); err != nil {
		return conversationFacts{}, err
	}
	if c.Head == nil {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	meta, err := c.meta(string(id))
	if err != nil {
		return conversationFacts{}, err
	}
	if meta == nil || meta.RootID == "" {
		return conversationFacts{}, catalogError(seam.CodeConversationMissing, "conversation_meta_missing", "The exact conversation has no saved title or lineage.")
	}
	return projectCatalogFacts(id, *root, *c.Head, *meta, c.LastTurn.UTC(), c.MessageCount), nil
}

func (c transcriptIndexCatalog) coordinate(id string) (Head, string, error) {
	if err := c.committedError(); err != nil {
		return Head{}, "", err
	}
	if c.Head == nil {
		return Head{}, "", &NotFoundError{ConversationID: id}
	}
	root, err := c.root()
	if root == nil {
		return *c.Head, "", err
	}
	return *c.Head, root.StandingAgentID, nil
}

func (r *indexedFactRead) readCatalog(ctx context.Context, catalog *transcriptIndexCatalog) error {
	r.SelectedEntries = 1
	return r.section(ctx, transcriptIndexCatalogSection, "", catalog)
}

// The committed projection only publishes consecutive positive generations.
// Generation zero is optional for legacy transcripts.
func indexedHeadKey(generation int64) string {
	return "head/" + strconv.FormatInt(generation, 10)
}
