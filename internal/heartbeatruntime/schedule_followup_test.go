package heartbeatruntime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPauseStopsUnqueuedRun(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(map[bool]string{false: "one", true: "all"}[all], func(t *testing.T) {
			f := newRunFixture(t)
			f.service.admitWake = func(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error) {
				return seam.WakeAdmission{}, context.DeadlineExceeded
			}
			f.pass(0)
			ctx, ep := context.Background(), f.chat.Endpoint
			s := f.schedule()
			cmd := seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID, Destination: s.Destination, IntervalSeconds: s.IntervalSeconds, Prompt: s.Prompt}
			var err error
			if all {
				_, err = f.service.PauseAll(ctx, ep)
			} else {
				_, err = f.service.Update(ctx, ep, cmd)
			}
			if err != nil {
				t.Fatal(err)
			}
			f.service.admitWake = f.inbox.AdmitInboxWake
			f.pass(10 * time.Minute)
			if o := f.last(); o.Resolution != seam.HeartbeatResolutionCancelled || !strings.Contains(o.HoldReason, "paused") || len(f.queued()) != 0 || len(f.service.ScheduleAlerts(ctx)) != 0 {
				t.Fatalf("paused: resolution=%s cause=%s queued=%d", o.Resolution, o.HoldReason, len(f.queued()))
			}
			if all {
				_, err = f.service.ResumeAll(ctx, ep)
			} else {
				cmd.Enabled, cmd.CommandID = true, seam.NewOpaqueID()
				_, err = f.service.Store.Update(ctx, ep.PrincipalID, cmd, 1)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Resume computes the next slot against the wall clock, not the fixture clock.
			f.pass(f.schedule().NextDueAt.Sub(f.now))
			if f.last().DueSequence != 2 || len(f.queued()) != 1 {
				t.Fatal("next due did not run alone")
			}
		})
	}
}

// Lose the admission response after the real inbox write. Only the claim is saved.
func unattached(f *runFixture, _ savedFixture) {
	f.service.admitWake = func(ctx context.Context, p *conversation.WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		if _, err := f.inbox.AdmitInboxWake(ctx, p, cmd); err != nil {
			f.t.Fatal(err)
		}
		return seam.WakeAdmission{}, context.DeadlineExceeded
	}
	f.pass(0)
	if f.last().WakeOriginID != "" || len(f.queued()) != 1 {
		f.t.Fatal("expected one unattached wake")
	}
}

func TestRestartFindsTakenUnattachedWake(t *testing.T) {
	inProcesses(t, func(f *runFixture, s savedFixture) { unattached(f, s); accept(f) }, func(f *runFixture, s savedFixture) {
		f.pass(time.Minute)
		f.pass(time.Second)
		if o := f.last(); o.OccurrenceID != s.Occurrence || o.WakeOriginID == "" || len(f.queued()) != 0 || o.Resolution != seam.HeartbeatResolutionInterrupted {
			t.Fatalf("taken: wake=%s queued=%d resolution=%s", o.WakeOriginID, len(f.queued()), o.Resolution)
		}
	})
}

func TestRestartFindsLateUnattachedWake(t *testing.T) {
	inProcesses(t, unattached, func(f *runFixture, s savedFixture) {
		f.pass(queueWindow)
		if o := f.last(); heartbeat.RunEnded(o) || len(f.queued()) != 1 || o.WakeOriginID != f.queued()[0].ItemID || len(f.service.ScheduleAlerts(context.Background())) != 0 {
			t.Fatalf("late: wake=%s cause=%s", o.WakeOriginID, o.HoldReason)
		}
		f.pass(time.Hour)
		if f.last().OccurrenceID != s.Occurrence || len(f.queued()) != 1 {
			t.Fatal("next due queued alongside original")
		}
	})
}

func TestReleaseLatestAfterRestartClearsPriorAlert(t *testing.T) {
	f := newRunFixture(t)
	f.pass(0)
	f.end(seam.HeartbeatResolutionFailed, "failed")
	f.pass(time.Hour)
	f.end(seam.HeartbeatResolutionCancelled, "cancelled")
	f.restart()
	ctx := context.Background()
	if len(f.service.ScheduleAlerts(ctx)) != 1 {
		t.Fatal("missing prior alert")
	}
	if _, err := f.service.Release(ctx, f.chat.Endpoint, seam.HeartbeatReleaseCommand{CommandID: seam.NewOpaqueID(), OccurrenceID: f.last().OccurrenceID}); err != nil {
		t.Fatal(err)
	}
	if f.schedule().BadRun != nil || len(f.service.ScheduleAlerts(ctx)) != 0 {
		t.Fatal("prior alert remains after release")
	}
}
