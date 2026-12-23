package heartbeatruntime

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A daily report paused before it was due and resumed after still comes, once.
func TestARunDueDuringAPauseRunsOnceAfterResume(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "all"}[all], func(t *testing.T) {
			f := newRunFixture(t)
			ctx, ep, s := context.Background(), f.chat.Endpoint, f.schedule()
			set := func(enabled bool) {
				t.Helper()
				var err error
				switch {
				case all && enabled:
					_, err = f.service.ResumeAll(ctx, ep)
				case all:
					_, err = f.service.PauseAll(ctx, ep)
				default:
					_, err = f.service.Store.Update(ctx, ep.PrincipalID, seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID,
						Destination: s.Destination, IntervalSeconds: s.IntervalSeconds, Prompt: s.Prompt, Enabled: enabled}, 1)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			set(false)
			f.pass(150 * time.Minute) // three due times pass
			if len(f.queued()) != 0 {
				t.Fatal("a paused schedule queued a run")
			}
			set(true)
			f.pass(time.Second)
			f.pass(time.Second)
			if o := f.last(); len(f.queued()) != 1 || o.DueSequence != 1 || !f.schedule().NextDueAt.After(f.now) {
				t.Fatalf("after resume: queued=%d run=%+v next=%v", len(f.queued()), o, f.schedule().NextDueAt)
			}
		})
	}
}
