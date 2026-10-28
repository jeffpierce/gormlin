package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// FactHistory returns every value a conversation fact was written with,
// oldest first. ReadFact is the last of these.
func (f *TranscriptFiles) FactHistory(ctx context.Context, conversationID, name string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return nil, fmt.Errorf("list conversation transcripts in %s: %w", f.root, err)
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil || len(raw) == 0 {
			slog.Default().Warn("conversation transcript name is not a conversation identity", "module", string(seam.ModuleConversation),
				"file", name, "error", decodeErr)
			continue
		}
		ids = append(ids, string(raw))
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
