package message

import (
	"bytes"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const startParent = "standing-agent-parent"

func startItem(id string, origin seam.InboxOrigin, ref, text string) seam.InboxItem {
	return seam.InboxItem{ItemID: seam.OpaqueID(id), Origin: origin, SourceRef: ref, Content: seam.TextContent(text), State: "pending"}
}

// startCommand is the command startInboxTurn hands to Send for a batch.
func startCommand(items []seam.InboxItem) seam.SendCommand {
	return seam.SendCommand{InboxItems: inboxIDs(items), InboxBatch: items, Input: seam.InboxContent(items)}
}

func TestStartTurnAgentSteerKeepsOriginAndSourceRef(t *testing.T) {
	items := []seam.InboxItem{startItem("steer", seam.InboxOriginAgent, startParent, "use the other table")}
	turn := initialWorkingTurn(startCommand(items), nil)
	if len(turn.ControlLinks) != 1 {
		t.Fatalf("links=%+v", turn.ControlLinks)
	}
	link := turn.ControlLinks[0]
	if link.InboxItemID != "steer" || link.InboxOrigin != seam.InboxOriginAgent || link.InboxSourceRef != startParent {
		t.Fatalf("link lost the sender: %+v", link)
	}
	blocks := turn.Content.Blocks
	if got := blocks[link.InboxBlockStart : link.InboxBlockStart+link.InboxBlockCount]; len(got) != 1 || got[0].Text != "use the other table" {
		t.Fatalf("link range %d+%d is not the steer text: %+v", link.InboxBlockStart, link.InboxBlockCount, blocks)
	}
}

func TestStartTurnMixedBatchKeepsPerItemAttribution(t *testing.T) {
	items := []seam.InboxItem{
		startItem("agent", seam.InboxOriginAgent, "other-agent", "from agent"),
		startItem("operator", seam.InboxOriginOperator, "", "from operator"),
		startItem("job", seam.InboxOriginJob, "job j1", "from job"),
	}
	turn := initialWorkingTurn(startCommand(items), nil)
	want := map[string]struct {
		origin seam.InboxOrigin
		ref    string
	}{"agent": {seam.InboxOriginAgent, "other-agent"}, "operator": {seam.InboxOriginOperator, ""}, "job": {seam.InboxOriginJob, "job j1"}}
	if len(turn.ControlLinks) != len(items) {
		t.Fatalf("links=%+v", turn.ControlLinks)
	}
	for i, link := range turn.ControlLinks {
		w := want[string(link.InboxItemID)]
		got := turn.Content.Blocks[link.InboxBlockStart : link.InboxBlockStart+link.InboxBlockCount]
		if link.InboxOrigin != w.origin || link.InboxSourceRef != w.ref || len(got) != 1 || got[0].Text != items[i].Content.Blocks[0].Text {
			t.Fatalf("item %s: link=%+v blocks=%+v", link.InboxItemID, link, got)
		}
	}
}

func TestStartTurnOperatorMessageIsUnchanged(t *testing.T) {
	items := []seam.InboxItem{startItem("op", seam.InboxOriginOperator, "", "continue")}
	cmd := startCommand(items)
	turn := initialWorkingTurn(cmd, nil)
	if !reflect.DeepEqual(turn.Content, cmd.Input) || turn.Sequence != 0 || turn.Role != seam.WorkingTurnUser {
		t.Fatalf("operator turn content changed: %+v", turn)
	}
	// The operator's own text has no label block, so its range is the whole input.
	if len(turn.ControlLinks) != 1 || turn.ControlLinks[0].InboxOrigin != seam.InboxOriginOperator ||
		turn.ControlLinks[0].InboxSourceRef != "" || turn.ControlLinks[0].InboxBlockStart != 0 || turn.ControlLinks[0].InboxBlockCount != 1 {
		t.Fatalf("operator link: %+v", turn.ControlLinks)
	}
	// A send that is not from the inbox has no batch, so no links at all.
	direct := seam.SendCommand{Input: seam.TextContent("hello")}
	if got := initialWorkingTurn(direct, nil); got.ControlLinks != nil || !reflect.DeepEqual(got.Content, direct.Input) {
		t.Fatalf("direct send changed: %+v", got)
	}
}

// Mirror of conversation/inbox_delivery.go:70-80, kept here so the start turn
// and the tool-boundary turn cannot drift apart for the same batch.
func toolBoundaryLinks(items []seam.InboxItem) []seam.WorkingTurnControlLink {
	var blocks []seam.ContentBlock
	if digest, ok := seam.ChildResultDigest(items); ok {
		blocks = append(blocks, digest)
	}
	var links []seam.WorkingTurnControlLink
	for _, item := range items {
		expanded := seam.InboxContent([]seam.InboxItem{item})
		start := len(blocks) + len(expanded.Blocks) - len(item.Content.Blocks)
		blocks = append(blocks, expanded.Blocks...)
		links = append(links, seam.WorkingTurnControlLink{InboxItemID: item.ItemID, InboxEditedBy: item.EditedBy, InboxProvenance: item.Provenance,
			InboxOrigin: item.Origin, InboxSourceRef: item.SourceRef, InboxChildResult: item.ChildResult, InboxTransport: item.Transport,
			InboxBlockStart: start, InboxBlockCount: len(item.Content.Blocks)})
	}
	return links
}

func TestStartTurnLinksMatchToolBoundaryLinks(t *testing.T) {
	result := func(id string) seam.InboxItem {
		item := startItem("child-"+id, seam.InboxOriginAgent, "child result "+id, "result "+id)
		item.ChildResult = &seam.InboxChildResult{Kind: seam.InboxChildResultV1, ResultID: seam.OpaqueID(id)}
		return item
	}
	edited := startItem("edited", seam.InboxOriginAgent, startParent, "edited steer")
	edited.EditedBy, edited.Transport = "operator-1", "discord"
	edited.Provenance = &seam.TranscriptProvenance{Kind: seam.TranscriptSourceAutomated}
	agentMessage := startItem("msg", seam.InboxOriginAgent, "standing agent a", "hello")
	agentMessage.AgentMessage = &seam.InboxAgentMessage{SenderID: "a", SenderName: "A", TargetID: "b", Urgency: "normal"}
	for name, items := range map[string][]seam.InboxItem{
		"mixed":                     {startItem("op", seam.InboxOriginOperator, "", "one"), edited, startItem("job", seam.InboxOriginJob, "job j", "two"), agentMessage},
		"child results with digest": {result("r1"), startItem("op", seam.InboxOriginOperator, "", "after"), result("r2")},
		"operator only":             {startItem("op", seam.InboxOriginOperator, "", "only")},
	} {
		if got, want := startInboxLinks(items), toolBoundaryLinks(items); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s:\nstart %+v\ntool  %+v", name, got, want)
		}
	}
}

func TestStartTurnHostImageNoteOwnsNoBlock(t *testing.T) {
	note := seam.InboxItem{ItemID: "note", Origin: seam.InboxOriginWake, SourceRef: "Host", State: "pending",
		Content: seam.TextContent("Host: the operator did not see image aaaa (generated) on desktop: decode")}
	items := []seam.InboxItem{note, startItem("steer", seam.InboxOriginAgent, startParent, "steer text")}
	turn := initialWorkingTurn(startCommand(items), nil)
	if len(turn.ControlLinks) != 2 || turn.ControlLinks[0].InboxItemID != "note" || turn.ControlLinks[0].InboxBlockCount != 0 {
		t.Fatalf("note link: %+v", turn.ControlLinks)
	}
	link := turn.ControlLinks[1]
	if got := turn.Content.Blocks[link.InboxBlockStart : link.InboxBlockStart+link.InboxBlockCount]; len(got) != 1 || got[0].Text != "steer text" {
		t.Fatalf("steer range after the combined note block: %+v in %+v", link, turn.Content.Blocks)
	}
}

func TestStartTurnLayoutMismatchDropsLinksAndSaysSo(t *testing.T) {
	items := []seam.InboxItem{startItem("steer", seam.InboxOriginAgent, startParent, "text")}
	cmd := startCommand(items)
	cmd.Input = seam.TextContent("not the batch layout") // one block; the batch lays out two
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	if turn := initialWorkingTurn(cmd, log); turn.ControlLinks != nil || len(turn.Content.Blocks) != 1 {
		t.Fatalf("mismatched input kept links: %+v", turn)
	}
	if out := logs.String(); !strings.Contains(out, "message: inbox batch does not match the accepted input") || !strings.Contains(out, "decision_point=inbox_start_links") {
		t.Fatalf("mismatch was not logged: %q", out)
	}
}
