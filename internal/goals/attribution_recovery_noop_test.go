package goals

import (
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func repairFixture(t testing.TB, s *Store, n int) seam.GoalUsageAttributionRepair {
	t.Helper()
	r := lockTestCreate(t, s, "repair")
	g, err := s.load(r.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		g.body.Children = append(g.body.Children, childRecord{WorkOriginID: seam.OpaqueID(fmt.Sprint(i)), ParentOperationID: "parent", GoalRevision: r.Revision, LinkedAt: time.Now().UTC(), State: "completed"})
	}
	if err = s.save(g); err != nil {
		t.Fatal(err)
	}
	return seam.GoalUsageAttributionRepair{Candidate: seam.GoalChildAttributionCandidate{GoalID: r.GoalID, GoalRevision: r.Revision, StandingAgentID: "agent", PrincipalID: "p", WorkOriginID: "0", ParentOperationID: "parent"}, Disposition: "no_usage_attempts"}
}

func TestRepeatRepairSkipsSavePlan(t *testing.T) {
	s, h, _ := attributionStore(t, time.Hour)
	repair := repairFixture(t, s, 1)
	c := repair.Candidate
	record := func() {
		t.Helper()
		if changed, err := s.RecordGoalUsageAttributionRepair(t.Context(), repair); err != nil || changed {
			t.Fatalf("accounting changed=%v err=%v", changed, err)
		}
	}
	before := sidecarBytes(t, h, c.GoalID)
	record()
	if sidecarBytes(t, h, c.GoalID) <= before {
		t.Fatal("lost new observation without accounting change")
	}
	s.unchanged.logged = time.Now()
	record()
	if s.unchanged.count != 0 {
		t.Fatal("duplicate repair entered history save planning")
	}
	if err := s.AttributeUsageAttempt(t.Context(), c.GoalID, c.GoalRevision, "pending", "primary"); err != nil {
		t.Fatal(err)
	}
	record()
	if membershipsOnDisk(t, h, c.GoalID) != 1 {
		t.Fatal("duplicate repair failed to flush pending membership")
	}
}

func BenchmarkRepeatRepair(b *testing.B) {
	h, err := homestest.Open(b, b.TempDir(), nil)
	if err != nil {
		b.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	repair := repairFixture(b, s, 1000)
	if _, err = s.RecordGoalUsageAttributionRepair(b.Context(), repair); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err = s.RecordGoalUsageAttributionRepair(b.Context(), repair); err != nil {
			b.Fatal(err)
		}
	}
}
