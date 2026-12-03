package contextplan

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A worker's former parent is an ordinary agent in the attributed source: its
// items are quoted inbox:agent, the operator stays operator, and there is no
// delegator author.
const formerParentID = "agent-parent"

func committedAuthors(t *testing.T, items []seam.InboxItem, working bool) []string {
	t.Helper()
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
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = b["author"]
	}
	return out
}

func agentItem(ref, text string) seam.InboxItem {
	return seam.InboxItem{Origin: seam.InboxOriginAgent, SourceRef: ref, Content: seam.TextContent(text)}
}

func TestFormerParentSteerIsQuotedAsAgent(t *testing.T) {
	for _, working := range []bool{false, true} {
		got := committedAuthors(t, []seam.InboxItem{agentItem(formerParentID, "steer")}, working)
		// block 0 is the "Message from ..." label, block 1 the steer text.
		if len(got) != 2 || got[0] != "inbox:agent" || got[1] != "inbox:agent" {
			t.Fatalf("working=%v: %v", working, got)
		}
	}
}

func TestOperatorChatStaysOperator(t *testing.T) {
	op := seam.InboxItem{Origin: seam.InboxOriginOperator, Content: seam.TextContent("hi")}
	if got := committedAuthors(t, []seam.InboxItem{op}, false); len(got) != 1 || got[0] != AuthorOperator {
		t.Fatal(got)
	}
	op.SourceRef = formerParentID
	if got := committedAuthors(t, []seam.InboxItem{op}, false); got[len(got)-1] != AuthorOperator {
		t.Fatal(got)
	}
}

func TestMixedBatchKeepsPerItemAuthors(t *testing.T) {
	items := []seam.InboxItem{
		agentItem(formerParentID, "from parent"),
		{Origin: seam.InboxOriginOperator, Content: seam.TextContent("operator text")},
		agentItem("agent-other", "from other"),
	}
	want := []string{"inbox:agent", "inbox:agent", AuthorOperator, "inbox:agent", "inbox:agent"}
	for _, working := range []bool{false, true} {
		got := committedAuthors(t, items, working)
		if len(got) != len(want) {
			t.Fatalf("working=%v: %v", working, got)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("working=%v block %d: got %v want %v", working, i, got, want)
			}
		}
	}
}

func TestPrepareQuotesParentSteerAsAgent(t *testing.T) {
	seq := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("parent steer"),
			ControlLinks: []seam.WorkingTurnControlLink{{InboxDeliveryState: "delivered", InboxOrigin: seam.InboxOriginAgent, InboxSourceRef: formerParentID, InboxBlockStart: 0, InboxBlockCount: 1}}},
		{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tail")},
	}}
	plan, err := Prepare(seam.DispatchRequest{WorkingTurns: &seq}, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.Source, `"author":"inbox:agent"`) || strings.Contains(plan.Source, "delegator") {
		t.Fatalf("parent steer not quoted as inbox:agent: %s", plan.Source)
	}
}
