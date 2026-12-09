package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FactHistory returns every value a conversation fact was written with,
// oldest first. ReadFact is the last of these.
func (f *TranscriptFiles) FactHistory(ctx context.Context, conversationID, name string) ([]json.RawMessage, error) {
	if name != factHead {
		values, _, err := readIndexedFactValues(ctx, f, conversationID, name, "fact_history", 0, false)
		return values, err
	}
	heads, err := headHistory(ctx, f, seam.OpaqueID(conversationID))
	if err != nil {
		return nil, err
	}
	var values []json.RawMessage
	for _, head := range heads {
		raw, err := json.Marshal(head)
		if err != nil {
			return nil, err
		}
		values = append(values, raw)
	}
	return values, nil
}

// ConversationIDs lists the conversations that have a transcript file in this
// folder. A file whose name is not a transcript name is not a conversation.
func (f *TranscriptFiles) ConversationIDs(ctx context.Context) ([]string, error) {
	listed, err := f.listTranscripts(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(listed))
	for i, t := range listed {
		ids[i] = t.id
	}
	return ids, nil
}

// headHistory is every head a conversation has committed, oldest first.
func headHistory(ctx context.Context, files *TranscriptFiles, conversationID seam.OpaqueID) ([]Head, error) {
	var heads []Head
	err := withIndexedFactRead(ctx, files, string(conversationID), "head_history", factHead, 0, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		if err := catalog.committedError(); err != nil || catalog.Head == nil {
			return err
		}
		for gen := catalog.firstGeneration(); gen < catalog.Head.Generation; gen++ {
			head, err := r.head(ctx, gen)
			if err != nil {
				return err
			}
			heads = append(heads, head)
		}
		heads = append(heads, *catalog.Head)
		r.SelectedEntries = len(heads)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return heads, nil
}

func (c transcriptIndexCatalog) firstGeneration() int64 {
	if c.HasBaseHead {
		return 0
	}
	return 1
}

func (r *indexedFactRead) head(ctx context.Context, generation int64) (Head, error) {
	var head Head
	err := r.section(ctx, transcriptIndexCatalogSection, indexedHeadKey(generation), &head)
	if err == nil && (head.Generation != generation || head.ConversationID != r.ConversationID || head.HeadID == "") {
		err = &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("committed head page has different coordinates")}
	}
	return head, err
}

func indexedHeadAt(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID, generation int64, headID string) (Head, bool, error) {
	var head Head
	var found bool
	err := withIndexedFactRead(ctx, files, string(id), "head_lookup", factHead, 1, transcriptIndexTolerant, func(r *indexedFactRead) error {
		var catalog transcriptIndexCatalog
		if err := r.readCatalog(ctx, &catalog); err != nil {
			return err
		}
		if err := catalog.committedError(); err != nil {
			return err
		}
		r.SelectedEntries = 0
		if catalog.Head == nil || generation < catalog.firstGeneration() || generation > catalog.Head.Generation {
			return nil
		}
		head = *catalog.Head
		if generation != head.Generation {
			var err error
			head, err = r.head(ctx, generation)
			if err != nil {
				return err
			}
		}
		found = headID == "" || head.HeadID == headID
		if found {
			r.SelectedEntries = 1
		}
		return nil
	})
	if err != nil || !found {
		return Head{}, false, err
	}
	return head, true, nil
}

// headAtGeneration names the head committed at a past generation.
func headAtGeneration(ctx context.Context, conversation seam.OpaqueID, generation int) (seam.OpaqueID, error) {
	files, err := settledFiles()
	if err != nil {
		return "", err
	}
	head, found, err := indexedHeadAt(ctx, files, conversation, int64(generation), "")
	if err != nil {
		return "", err
	}
	if found {
		return seam.OpaqueID(head.HeadID), nil
	}
	slog.Default().Info("conversation: no head at generation", "module", string(seam.ModuleConversation),
		"conversation_id", conversation, "generation", generation)
	return "", catalogError(seam.CodeProtocolUnqualified, "branch_point_missing", "The chosen message has no saved head to branch from.")
}

// joinHeadRetained reports whether the exact head and generation exist.
func joinHeadRetained(ctx context.Context, coordinate seam.ConversationCoordinate) (bool, error) {
	_, found, err := retainedHead(ctx, coordinate)
	return found, err
}

// retainedHead finds the exact committed head of a coordinate.
func retainedHead(ctx context.Context, coordinate seam.ConversationCoordinate) (Head, bool, error) {
	files, err := settledFiles()
	if err != nil {
		return Head{}, false, err
	}
	if coordinate.HeadID == "" {
		return Head{}, false, nil
	}
	return indexedHeadAt(ctx, files, coordinate.ConversationID, int64(coordinate.Generation), string(coordinate.HeadID))
}

// joinLatestHead returns the newest head of a conversation.
func joinLatestHead(ctx context.Context, id seam.OpaqueID) (seam.OpaqueID, int, error) {
	files, err := settledFiles()
	if err != nil {
		return "", 0, err
	}
	head, err := transcriptHead(ctx, files, string(id))
	var missing *NotFoundError
	if errors.As(err, &missing) {
		return "", 0, catalogError(seam.CodeConversationMissing, "conversation_head_missing", "The exact conversation has no saved head.")
	}
	if err != nil {
		return "", 0, err
	}
	return seam.OpaqueID(head.HeadID), int(head.Generation), nil
}
