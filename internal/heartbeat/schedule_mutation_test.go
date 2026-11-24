package heartbeat

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestScheduleDeleteKeepsClaimedOccurrence(t *testing.T) {
	ctx := t.Context()
	const owner = seam.OpaqueID("owner")
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	destination := seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"}
	now := time.Now().UTC()
	schedule, err := store.Create(ctx, owner, seam.HeartbeatScheduleCreate{
		StandingAgentID: "agent", Destination: destination, IntervalSeconds: 60, Prompt: seam.TextContent("check"),
		ExpectedConfigRevision: 1, FirstDueAt: now, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := store.ClaimDue(ctx, owner, seam.HeartbeatScheduleClaim{
		CommandID: "claim", ScheduleID: schedule.ScheduleID, Now: now, CurrentDestination: destination, QualifiedConfigRevision: 1,
	})
	if err != nil || !claim.Claimed || claim.Occurrence == nil {
		t.Fatalf("claim did not admit a wake: %+v, %v", claim, err)
	}

	update := seam.HeartbeatScheduleUpdate{CommandID: "update", ScheduleID: schedule.ScheduleID, StandingAgentID: "agent",
		Destination: destination, ExpectedConfigRevision: 1, IntervalSeconds: 60, Prompt: seam.TextContent("updated check"), Enabled: true}
	saved, err := store.Update(ctx, owner, update)
	if err != nil || saved.Revision <= schedule.Revision || saved.LastOccurrenceID != claim.Occurrence.OccurrenceID {
		t.Fatalf("update did not preserve the already-claimed occurrence: %+v, %v", saved, err)
	}

	deleteSchedule := seam.HeartbeatScheduleDelete{CommandID: "delete", ScheduleID: schedule.ScheduleID}
	if err := store.Delete(ctx, owner, deleteSchedule); err != nil {
		t.Fatal(err)
	}
	if page, err := store.List(ctx, owner, "", 10); err != nil || len(page.Schedules) != 0 {
		t.Fatalf("deleted schedule still listed: %+v, %v", page, err)
	}
	if ongoing, err := store.ReadOccurrence(ctx, owner, claim.Occurrence.OccurrenceID); err != nil || ongoing.State != claim.Occurrence.State {
		t.Fatalf("delete affected the admitted occurrence: %+v, %v", ongoing, err)
	}
}
