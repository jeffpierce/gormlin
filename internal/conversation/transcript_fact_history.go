package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FactHistory returns every value a conversation fact was written with,
// oldest first. ReadFact is the last of these.
func (f *TranscriptFiles) FactHistory(ctx context.Context, conversationID, name string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "fact_history")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	if name == factHead {
		projection := state.committedOf(conversationID)
		if projection.err != nil {
			return nil, projection.err
		}
		var out []json.RawMessage
		for _, head := range projection.p.heads {
			raw, err := json.Marshal(head)
			if err != nil {
				return nil, err
			}
			out = append(out, raw)
		}
		return out, nil
	}
	var out []json.RawMessage
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == name {
			out = append(out, append(json.RawMessage(nil), line.Value...))
		}
	}
	return out, nil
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
	raws, err := files.FactHistory(ctx, string(conversationID), factHead)
	if err != nil {
		return nil, err
	}
	heads := make([]Head, 0, len(raws))
	for i, raw := range raws {
		var head Head
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, fmt.Errorf("decode head fact %d of conversation %s: %w", i, conversationID, err)
		}
		heads = append(heads, head)
	}
	return heads, nil
}

// headAtGeneration names the head committed at a past generation.
func headAtGeneration(ctx context.Context, conversation seam.OpaqueID, generation int) (seam.OpaqueID, error) {
	files, err := settledFiles()
	if err != nil {
		return "", err
	}
	heads, err := headHistory(ctx, files, conversation)
	if err != nil {
		return "", err
	}
	for i := len(heads) - 1; i >= 0; i-- {
		if heads[i].Generation == int64(generation) {
			return seam.OpaqueID(heads[i].HeadID), nil
		}
	}
	slog.Default().Info("conversation: no head at generation", "module", string(seam.ModuleConversation),
		"conversation_id", conversation, "generation", generation, "heads", len(heads))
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
	heads, err := headHistory(ctx, files, coordinate.ConversationID)
	if err != nil {
		return Head{}, false, err
	}
	for _, head := range heads {
		if head.HeadID == string(coordinate.HeadID) && head.Generation == int64(coordinate.Generation) {
			return head, true, nil
		}
	}
	return Head{}, false, nil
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
