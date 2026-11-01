package heartbeat

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// With the in-process occurrence book empty, the saved last-occurrence record
// of a schedule rebuilds the occurrence: an unresolved one is held as
// interrupted by the restart, a resolved one keeps its resolution.
func TestRebuildLastFromSavedSchedule(t *testing.T) {
	s := &Store{occurrences: map[string]*seam.HeartbeatOccurrence{}}
	unrun := &seam.HeartbeatSchedule{ScheduleID: "s1", PrincipalID: "p", LastOccurrenceID: "o1", LastDueSequence: 3, LastWakeOriginID: "w1"}
	if ok, interrupted := s.rebuildLast(unrun); !ok || !interrupted {
		t.Fatalf("unresolved last occurrence: rebuilt=%v interrupted=%v", ok, interrupted)
	}
	o := s.occurrences["o1"]
	if o.State != seam.HeartbeatOccurrenceHeld || o.Resolution != seam.HeartbeatResolutionInterrupted || o.HoldReason != RestartHoldReason || unrun.LastHoldReason != RestartHoldReason {
		t.Fatalf("unrun occurrence not marked: %+v schedule hold %q", o, unrun.LastHoldReason)
	}
	done := &seam.HeartbeatSchedule{ScheduleID: "s2", PrincipalID: "p", LastOccurrenceID: "o2", LastWakeOriginID: "w2", LastResolution: seam.HeartbeatResolutionCompleted}
	if ok, interrupted := s.rebuildLast(done); !ok || interrupted {
		t.Fatalf("resolved last occurrence: rebuilt=%v interrupted=%v", ok, interrupted)
	}
	if s.occurrences["o2"].Resolution != seam.HeartbeatResolutionCompleted || s.occurrenceOpen("p", "s2") {
		t.Fatalf("completed occurrence rebuilt as %+v", s.occurrences["o2"])
	}
	held := &seam.HeartbeatSchedule{ScheduleID: "s3", PrincipalID: "p", LastOccurrenceID: "o3", LastHoldReason: "destination_changed"}
	s.rebuildLast(held)
	if got := s.occurrences["o3"]; got.HoldReason != "destination_changed" || got.Resolution != "" || held.LastHoldReason != "destination_changed" {
		t.Fatalf("held occurrence rebuilt as %+v", got)
	}
}
