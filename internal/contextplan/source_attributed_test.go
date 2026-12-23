package contextplan

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
)

func TestAttributedInboxBatch(t *testing.T) {
	items := []seam.InboxItem{
		{Origin: seam.InboxOriginAgent, SourceRef: "other", Content: seam.TextContent("agent text")},
		{Origin: seam.InboxOriginOperator, Content: seam.TextContent("operator text")},
	}
	for _, working := range []bool{false, true} {
		e := seam.TranscriptEntry{InboxItems: items, Input: seam.InboxContent(items), Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated}}
		if working {
			e.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: e.Input}}}
		}
		row := rowsFor(SourceViewAttributed).entry(e).(map[string]any)
		var blocks []map[string]string
		if working {
			blocks = row["turn_data"].([]any)[0].(map[string]any)["quoted_data"].([]map[string]string)
		} else {
			blocks = row["user_data"].([]map[string]string)
		}
		if blocks[1]["author"] != "inbox:agent" || blocks[2]["author"] != AuthorOperator {
			t.Fatalf("working=%v: %#v", working, blocks)
		}
	}
}

func TestAttributedOldInboxUsesBatchAuthor(t *testing.T) {
	e := seam.TranscriptEntry{Input: seam.TextContent("old"), Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceHuman}}
	blocks := rowsFor(SourceViewAttributed).entry(e).(map[string]any)["user_data"].([]map[string]string)
	if blocks[0]["author"] != AuthorOperator {
		t.Fatal(blocks)
	}
}
