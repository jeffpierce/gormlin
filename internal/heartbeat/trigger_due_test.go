package heartbeat

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A trigger schedule's zero NextDueAt means "not due". Read as "due long ago"
// it would wake the scheduler and claim on every pass. This holds the rule at
// the three readers (NextWake, ClaimDue, a restart) and the claim's reset.
func TestTriggerScheduleIsNotDueUntilFired(t *testing.T) {
	ctx, p := context.Background(), seam.OpaqueID("p")
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	dest := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	trig := &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r"}
	sch, err := s.Create(ctx, p, seam.HeartbeatScheduleCreate{StandingAgentID: "a", Destination: dest, ExpectedConfigRevision: 1,
		Trigger: trig, Prompt: seam.TextContent("go"), Enabled: true, FirstDueAt: time.Now().Add(-time.Hour)})
	if err != nil || !sch.NextDueAt.IsZero() {
		t.Fatalf("create: %v next_due_at=%v", err, sch.NextDueAt)
	}
	claim := seam.HeartbeatScheduleClaim{CommandID: "k", ScheduleID: sch.ScheduleID, Now: time.Now().UTC(), CurrentDestination: dest, QualifiedConfigRevision: 1}
	if due, _, _ := s.NextWake(ctx, p); !due.IsZero() {
		t.Fatalf("NextWake woke for an unfired trigger: %v", due)
	}
	if r, _ := s.ClaimDue(ctx, p, claim); r.Claimed {
		t.Fatal("an unfired trigger schedule was claimed")
	}
	if r, err := s.Fire(ctx, p, seam.MCPResourceUpdate{Server: "srv", URI: "x://r"}, nil); err != nil || r.Entries[0].Outcome != seam.HeartbeatFireFired {
		t.Fatalf("fire: %v %+v", err, r)
	}
	claim.Now = time.Now().UTC()
	if r, err := s.ClaimDue(ctx, p, claim); err != nil || !r.Claimed {
		t.Fatalf("a fired trigger schedule was not claimed: %v", err)
	}
	if got, _ := s.Read(ctx, p, sch.ScheduleID); !got.NextDueAt.IsZero() || got.LastClaimedAt.IsZero() {
		t.Fatalf("after claim: next_due_at=%v last_claimed_at=%v", got.NextDueAt, got.LastClaimedAt)
	}
	restarted := NewStore(h, nil)
	if due, _, err := restarted.NextWake(ctx, p); err != nil || !due.IsZero() {
		t.Fatalf("after restart NextWake: %v %v", due, err)
	}
}
