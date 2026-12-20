package heartbeat

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func newTriggerStore(t *testing.T) (*Store, context.Context, seam.OpaqueID) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(h, nil), context.Background(), seam.OpaqueID("p")
}

func createTrigger(t *testing.T, s *Store, ctx context.Context, p seam.OpaqueID, dest seam.ConversationCoordinate, trig *seam.HeartbeatTrigger) seam.HeartbeatSchedule {
	t.Helper()
	sch, err := s.Create(ctx, p, seam.HeartbeatScheduleCreate{StandingAgentID: "a", Destination: dest,
		Trigger: trig, Prompt: seam.TextContent("read the tab"), Enabled: true, FirstDueAt: time.Now()}, 1)
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	return sch
}

// A browser_tab trigger's selector and URI normalize, and the fields that do
// not belong to its kind are refused rather than saved as a schedule that can
// never match a notice.
func TestBrowserTabTriggerNormalization(t *testing.T) {
	s, ctx, p := newTriggerStore(t)
	dest := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	good := createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t", Selector: " #messages ", MinGapSeconds: 5, WhileBusy: seam.HeartbeatWhileBusyDrop})
	if good.Trigger == nil || good.Trigger.Selector != "#messages" || good.Trigger.Server != "" || good.Trigger.Kind != seam.HeartbeatTriggerBrowserTab {
		t.Fatalf("saved trigger = %+v", good.Trigger)
	}
	bad := []*seam.HeartbeatTrigger{
		{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t", Selector: "#m", Server: "srv"},
		{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t"},
		{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r", Selector: "#m"},
		{Kind: seam.HeartbeatTriggerMCPResource, URI: "x://r", Selector: "#m"},
		{Kind: "something_else", Server: "srv", URI: "x://r"},
	}
	for i, trig := range bad {
		if _, err := s.Create(ctx, p, seam.HeartbeatScheduleCreate{StandingAgentID: "a", Destination: dest,
			Trigger: trig, Prompt: seam.TextContent("go"), Enabled: true, FirstDueAt: time.Now()}, 1); err == nil {
			t.Errorf("case %d: an invalid trigger was saved: %+v", i, trig)
		}
	}
}

// Wants of the two kinds stay apart: the MCP client is handed only
// mcp_resource pairs and the browser only browser_tab (url, selector) pairs.
func TestTriggerWantsSeparateKinds(t *testing.T) {
	s, ctx, p := newTriggerStore(t)
	dest := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r", MinGapSeconds: 5})
	createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t", Selector: "#messages", MinGapSeconds: 5})
	createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/t", Selector: "#messages", MinGapSeconds: 5})

	wants, err := s.TriggerWants(ctx, p)
	if err != nil || len(wants) != 1 || wants[0].Server != "srv" || wants[0].URI != "x://r" {
		t.Fatalf("TriggerWants = %+v, %v", wants, err)
	}
	tabs, err := s.TriggerTabWants(ctx, p)
	if err != nil || len(tabs) != 1 || tabs[0].URL != "https://chat.example/t" || tabs[0].Selector != "#messages" {
		t.Fatalf("TriggerTabWants = %+v, %v", tabs, err)
	}
}

// A browser_tab notice fires only browser_tab schedules of that exact URL; an
// MCP notice never fires them, and a tab notice never fires an MCP schedule.
func TestBrowserTabNoticeFiresOnlyItsOwnKind(t *testing.T) {
	s, ctx, p := newTriggerStore(t)
	dest := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	tabA := createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/a", Selector: "#m", MinGapSeconds: 0})
	tabB := createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/b", Selector: "#m", MinGapSeconds: 0})
	mcp := createTrigger(t, s, ctx, p, dest, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "https://chat.example/a", MinGapSeconds: 0})

	// An MCP notice naming the same URI does not fire the tab schedule.
	if r, err := s.Fire(ctx, p, seam.MCPResourceUpdate{Server: "srv", URI: "https://chat.example/a"}, nil); err != nil || r.Matched != 1 || r.Entries[0].ScheduleID != mcp.ScheduleID {
		t.Fatalf("mcp notice: %v %+v", err, r)
	}
	if got, _ := s.Read(ctx, p, tabA.ScheduleID); !got.NextDueAt.IsZero() {
		t.Fatal("an MCP notice made a browser_tab schedule due")
	}

	notice := seam.MCPResourceUpdate{Kind: seam.HeartbeatTriggerBrowserTab, URI: "https://chat.example/a", ObservedAt: time.Now().UTC()}
	r, err := s.Fire(ctx, p, notice, nil)
	if err != nil || r.Matched != 1 || r.Entries[0].ScheduleID != tabA.ScheduleID || r.Entries[0].Outcome != seam.HeartbeatFireFired {
		t.Fatalf("tab notice: %v %+v", err, r)
	}
	if got, _ := s.Read(ctx, p, tabA.ScheduleID); got.NextDueAt.IsZero() {
		t.Fatal("the matching browser_tab schedule was not made due")
	}
	if got, _ := s.Read(ctx, p, tabB.ScheduleID); !got.NextDueAt.IsZero() {
		t.Fatal("a browser_tab schedule for another URL was made due")
	}

	// Ten notices are one firing (already due).
	if r, err := s.Fire(ctx, p, notice, nil); err != nil || r.Entries[0].Outcome != seam.HeartbeatFireCoalesced {
		t.Fatalf("second tab notice: %v %+v", err, r)
	}
}
