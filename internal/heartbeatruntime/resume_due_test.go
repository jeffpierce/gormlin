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

// A change notice still waiting when its schedule is paused on its own runs
// once after Resume.
func TestANoticeWaitingAtAPauseRunsOnceAfterResume(t *testing.T) {
	f := newRunFixture(t)
	ctx, ep, s := context.Background(), f.chat.Endpoint, f.schedule()
	cmd := seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID, Destination: s.Destination, Prompt: s.Prompt, Enabled: true,
		Trigger: &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r"}}
	if saved, err := f.service.Store.Update(ctx, ep.PrincipalID, cmd, 1); err != nil || !saved.NextDueAt.IsZero() {
		t.Fatalf("watch: due=%v err=%v", saved.NextDueAt, err)
	}
	if r, err := f.service.Store.Fire(ctx, ep.PrincipalID, seam.MCPResourceUpdate{Server: "srv", URI: "x://r"}, nil); err != nil || len(r.Entries) != 1 || r.Entries[0].Outcome != seam.HeartbeatFireFired {
		t.Fatalf("notice: %+v err=%v", r, err)
	}
	cmd.CommandID, cmd.Enabled = seam.NewOpaqueID(), false
	if _, err := f.service.Update(ctx, ep, cmd); err != nil {
		t.Fatal(err)
	}
	f.now = time.Now().UTC() // a notice is stamped with the real clock
	f.pass(time.Second)
	if len(f.queued()) != 0 {
		t.Fatal("a paused schedule queued a run")
	}
	cmd.CommandID, cmd.Enabled = seam.NewOpaqueID(), true
	if _, err := f.service.Store.Update(ctx, ep.PrincipalID, cmd, 1); err != nil {
		t.Fatal(err)
	}
	f.pass(time.Second)
	f.pass(time.Second)
	if len(f.queued()) != 1 || f.schedule().LastDueSequence != 1 || !f.schedule().NextDueAt.IsZero() {
		t.Fatalf("after resume: queued=%d schedule=%+v", len(f.queued()), f.schedule())
	}
}
