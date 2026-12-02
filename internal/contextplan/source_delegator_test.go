package contextplan

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const parentID = "agent-parent"

func committedAuthors(t *testing.T, items []seam.InboxItem, parent string, working bool) []string {
	t.Helper()
	e := seam.TranscriptEntry{InboxItems: items, Input: seam.InboxContent(items), Provenance: &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated}}
	if working {
		e.WorkingTurns = &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: e.Input}}}
	}
	row := rowsFor(SourceViewAttributed, parent).entry(e).(map[string]any)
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

func TestDelegatorParentSteerIsDelegator(t *testing.T) {
	for _, working := range []bool{false, true} {
		got := committedAuthors(t, []seam.InboxItem{agentItem(parentID, "steer")}, parentID, working)
		// block 0 is the "Message from ..." label, block 1 the steer text.
		if len(got) != 2 || got[0] != AuthorDelegator || got[1] != AuthorDelegator {
			t.Fatalf("working=%v: %v", working, got)
		}
	}
}

func TestDelegatorOtherAgentStaysInboxAgent(t *testing.T) {
	for _, working := range []bool{false, true} {
		got := committedAuthors(t, []seam.InboxItem{agentItem("agent-other", "steer")}, parentID, working)
		if len(got) != 2 || got[0] != "inbox:agent" || got[1] != "inbox:agent" {
			t.Fatalf("working=%v: %v", working, got)
		}
	}
}

func TestDelegatorEmptyParentIsToday(t *testing.T) {
	got := committedAuthors(t, []seam.InboxItem{agentItem(parentID, "steer")}, "", false)
	if len(got) != 2 || got[0] != "inbox:agent" || got[1] != "inbox:agent" {
		t.Fatal(got)
	}
}

func TestDelegatorOperatorChatUnchanged(t *testing.T) {
	op := seam.InboxItem{Origin: seam.InboxOriginOperator, Content: seam.TextContent("hi")}
	got := committedAuthors(t, []seam.InboxItem{op}, parentID, false)
	if len(got) != 1 || got[0] != AuthorOperator {
		t.Fatal(got)
	}
	// Even a sender ref equal to the parent id does not turn operator chat into delegator.
	op.SourceRef = parentID
	got = committedAuthors(t, []seam.InboxItem{op}, parentID, false)
	if got[len(got)-1] != AuthorOperator {
		t.Fatal(got)
	}
}

func TestDelegatorMixedBatchStaysPerItem(t *testing.T) {
	items := []seam.InboxItem{
		agentItem(parentID, "from parent"),
		{Origin: seam.InboxOriginOperator, Content: seam.TextContent("operator text")},
		agentItem("agent-other", "from other"),
	}
	want := []string{AuthorDelegator, AuthorDelegator, AuthorOperator, "inbox:agent", "inbox:agent"}
	for _, working := range []bool{false, true} {
		got := committedAuthors(t, items, parentID, working)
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

func TestDelegatorActiveWorkingTurnControlLink(t *testing.T) {
	mk := func(ref string) []seam.WorkingTurn {
		return []seam.WorkingTurn{{Sequence: 3, Role: seam.WorkingTurnUser,
			Content:      seam.TextContent("steer text"),
			ControlLinks: []seam.WorkingTurnControlLink{{InboxOrigin: seam.InboxOriginAgent, InboxSourceRef: ref, InboxBlockStart: 0, InboxBlockCount: 1}}}}
	}
	author := func(ts []seam.WorkingTurn, parent string) string {
		rows := rowsFor(SourceViewAttributed, parent).turns(ts).([]any)
		return rows[0].(map[string]any)["quoted_data"].([]map[string]string)[0]["author"]
	}
	if got := author(mk(parentID), parentID); got != AuthorDelegator {
		t.Fatalf("parent steer: %s", got)
	}
	if got := author(mk("agent-other"), parentID); got != "inbox:agent" {
		t.Fatalf("other agent: %s", got)
	}
	if got := author(mk(parentID), ""); got != "inbox:agent" {
		t.Fatalf("empty parent: %s", got)
	}
}

func TestPreparePassesDelegatingParent(t *testing.T) {
	seq := seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("parent steer"),
			ControlLinks: []seam.WorkingTurnControlLink{{InboxDeliveryState: "delivered", InboxOrigin: seam.InboxOriginAgent, InboxSourceRef: parentID, InboxBlockStart: 0, InboxBlockCount: 1}}},
		{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tail")},
	}}
	for parent, want := range map[string]string{parentID: `"author":"delegator"`, "": `"author":"inbox:agent"`} {
		plan, err := Prepare(seam.DispatchRequest{WorkingTurns: &seq, DelegatingParentStandingAgentID: seam.OpaqueID(parent)}, nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(plan.Source, want) {
			t.Fatalf("parent=%q want %s in %s", parent, want, plan.Source)
		}
	}
}
