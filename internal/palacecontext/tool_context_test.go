package palacecontext

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A memory one lookup showed is not shown again by a tool call, and one a tool
// call showed is not shown again by a message, whatever the topic. The fake
// finds the same three memories every time and honors the skip the real
// pipeline asks, so what is left is habituation's own answer.
func TestShownMemoryIsNotRepeatedByEitherLookup(t *testing.T) {
	find := func(skip func(string, int64) bool) (hits []palace.WhiffRenderedHit) {
		for id := int64(1); id <= 3; id++ {
			if !skip("solo", id) {
				hits = append(hits, palace.WhiffRenderedHit{Database: "solo", MemoryID: id, Subject: "fixture"})
			}
		}
		return hits
	}
	service := New(nil, ScopedWhiffFunc(func(_ context.Context, req WhiffRequest) (result WhiffResult, _ error) {
		if req.ContextSource == toolContextSource {
			result.PreviousTurnHits = find(req.ContextSkip)
		} else {
			result.Hits = find(req.Skip)
		}
		return result, nil
	}), nil)
	req := seam.PalaceTurnContextRequest{ConversationID: "chat", Database: "solo", WorkspaceRoot: t.TempDir(), Prompt: "Using exec run; first topic"}
	lookup := func() seam.PalaceToolContext {
		found, err := service.LookupPalaceForTools(context.Background(), req)
		if err != nil || found == nil {
			t.Fatalf("lookup = %v, %v", found, err)
		}
		return found
	}
	// Two lookups run before either is delivered.
	first, second := lookup(), lookup()
	if _, shown := first.Show(); len(shown) != 2 || shown[0].MemoryID != 1 || shown[1].MemoryID != 2 {
		t.Fatalf("first tool result shows %+v, want memories 1 and 2", shown)
	}
	if _, shown := second.Show(); len(shown) != 1 || shown[0].MemoryID != 3 {
		t.Fatalf("second tool result shows %+v, want only memory 3", shown)
	}
	req.Prompt = "quite another subject altogether"
	if out, err := service.PreparePalaceTurnContext(context.Background(), req); err != nil || out.WhiffCount != 0 {
		t.Fatalf("message lookup repeated %d memories: %v", out.WhiffCount, err)
	}
	if text, _ := lookup().Show(); text != "" {
		t.Fatalf("tool lookup repeated a memory: %s", text)
	}
}
