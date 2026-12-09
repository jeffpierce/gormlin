package contextplan

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func floorRequest(floor int, gens ...int) seam.DispatchRequest {
	req := seam.DispatchRequest{History: seam.Transcript{HistoryFloor: floor,
		Conversation: seam.Conversation{ConversationID: "c", Generation: gens[len(gens)-1]}}}
	for _, g := range gens {
		req.History.Entries = append(req.History.Entries, seam.TranscriptEntry{ConversationGeneration: g,
			Input: seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: "turn"}}}})
	}
	return req
}

// What this shows (gormlin_bugs:654): a history read after a saved summary is
// never sent without a summary that covers what was left unread. With one,
// only the turns above the summary go out and the floor is settled.
func TestHistoryFloorNeedsACoveringSummary(t *testing.T) {
	req := floorRequest(37, 37, 38, 39, 40)
	if _, _, err := ProjectWithCompatibility(req, nil); !errors.Is(err, ErrHistoryBelowFloor) {
		t.Fatalf("no summary: err = %v, want ErrHistoryBelowFloor", err)
	}
	older := &seam.ContextCheckpoint{ID: "old", ConversationID: "c", CoveredGeneration: 30, Summary: "earlier work"}
	if HistoryFloorCovered(req.History, older) {
		t.Fatal("a summary through 30 cannot cover a history read after 37")
	}
	if _, _, err := ProjectWithCompatibility(req, older); !errors.Is(err, ErrHistoryBelowFloor) {
		t.Fatalf("older summary: err = %v, want ErrHistoryBelowFloor", err)
	}
	covering := &seam.ContextCheckpoint{ID: "cp", ConversationID: "c", CoveredGeneration: 37, Summary: "work through 37"}
	if !HistoryFloorCovered(req.History, covering) {
		t.Fatal("a plain summary through 37 covers a history read after 37")
	}
	out, _, err := ProjectWithCompatibility(req, covering)
	if err != nil {
		t.Fatal(err)
	}
	if out.History.HistoryFloor != 0 {
		t.Fatalf("projected floor = %d, want 0 once the summary covers it", out.History.HistoryFloor)
	}
	if len(out.History.Entries) != 3 || out.History.Entries[0].ConversationGeneration != 38 {
		t.Fatalf("projected %d entries starting at %d, want 3 starting at 38", len(out.History.Entries), out.History.Entries[0].ConversationGeneration)
	}
	if !HistoryFloorCovered(seam.Transcript{}, nil) {
		t.Fatal("a history read in full is always covered")
	}
}
