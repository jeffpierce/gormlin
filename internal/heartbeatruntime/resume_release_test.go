package heartbeatruntime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumeBeforeClaim(t *testing.T) {
	for _, kind := range []string{"interval", "cron", "trigger", "future"} {
		for _, bulk := range []bool{false, true} {
			for _, restart := range []bool{false, true} {
				name := kind + map[bool]string{false: "/one", true: "/all"}[bulk] + map[bool]string{false: "/live", true: "/restart"}[restart]
				t.Run(name, func(t *testing.T) {
					checkResumeBeforeClaim(t, kind, bulk, restart)
				})
			}
		}
	}
}

func checkResumeBeforeClaim(t *testing.T, kind string, bulk, restart bool) {
	f := newRunFixture(t)
	ctx, p := context.Background(), f.chat.Endpoint.PrincipalID
	s := f.schedule()
	due := time.Now().UTC().Add(-time.Minute)
	cmd := seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID, Destination: s.Destination, IntervalSeconds: s.IntervalSeconds, Prompt: s.Prompt, Enabled: true, NextDueAt: &due}
	switch kind {
	case "interval":
		due = due.Add(-2 * time.Hour)
	case "cron":
		cmd.IntervalSeconds, cmd.Cron = 0, "0 * * * *"
	case "future":
		due = time.Now().UTC().Add(10 * time.Minute)
	case "trigger":
		cmd.IntervalSeconds, cmd.NextDueAt, cmd.Trigger = 0, nil, &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r"}
	}
	update := func(enabled bool) {
		cmd.Enabled, cmd.CommandID = enabled, seam.NewOpaqueID()
		if _, err := f.service.Store.Update(ctx, p, cmd, 1); err != nil {
			t.Fatal(err)
		}
	}
	update(true)
	cmd.NextDueAt = nil
	if kind == "trigger" {
		if _, err := f.service.Store.Fire(ctx, p, seam.MCPResourceUpdate{Server: "srv", URI: "x://r"}, nil); err != nil || f.schedule().NextDueAt.IsZero() {
			t.Fatalf("fire: %v", err)
		}
	}
	if bulk {
		if _, err := f.service.PauseAll(ctx, f.chat.Endpoint); err != nil {
			t.Fatal(err)
		}
	} else {
		update(false)
	}
	if restart {
		f.restart()
	}
	f.now = time.Now().UTC()
	if bulk {
		if _, err := f.service.ResumeAll(ctx, f.chat.Endpoint); err != nil {
			t.Fatal(err)
		}
	} else {
		update(true)
	}
	next := f.schedule().NextDueAt
	f.pass(0)
	if f.schedule().LastOccurrenceID != "" || len(f.queued()) != 0 ||
		(kind == "trigger" && !next.IsZero()) ||
		(kind != "trigger" && !next.After(f.now)) ||
		(kind == "future" && !next.Equal(due)) ||
		(kind == "interval" && !next.Equal(due.Add(3*time.Hour))) {
		t.Fatalf("%s next=%v now=%v queued=%d", kind, next, f.now, len(f.queued()))
	}
}

// Block both the attachment save and the release save, leaving the pending claim on disk.
func releaseAfterFailedAttachment(f *runFixture, retry bool) {
	path := filepath.Join(f.homes.Files.Root(), "settings.json")
	f.service.admitWake = func(ctx context.Context, p *conversation.WorkProducer, cmd seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		a, err := f.inbox.AdmitInboxWake(ctx, p, cmd)
		if err != nil {
			f.t.Fatal(err)
		}
		if err = os.Rename(path, path+".saved"); err != nil {
			f.t.Fatal(err)
		}
		if err = os.Mkdir(path, 0700); err != nil {
			f.t.Fatal(err)
		}
		return a, nil
	}
	f.pass(0)
	o := f.last()
	if o.WakeOriginID == "" || !strings.Contains(f.logs.String(), "heartbeat.queueing_not_saved") {
		f.t.Fatal("attachment save did not fail")
	}
	release := func() error {
		_, err := f.service.Release(context.Background(), f.chat.Endpoint, seam.HeartbeatReleaseCommand{CommandID: seam.NewOpaqueID(), OccurrenceID: o.OccurrenceID})
		return err
	}
	if err := release(); err == nil || !strings.Contains(err.Error(), "save schedules") || len(f.queued()) != 1 || f.queued()[0].ItemID != o.WakeOriginID || f.last().Resolution != "" {
		f.t.Errorf("failed release: err=%v queued=%d resolution=%s", err, len(f.queued()), f.last().Resolution)
	}
	if err := os.Remove(path); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		f.t.Fatal(err)
	}
	if retry {
		if err := release(); err != nil {
			f.t.Fatal(err)
		}
		log := f.logs.String()
		if i := strings.Index(log, "heartbeat.occurrence_resolved"); i < 0 || i >= strings.Index(log, "heartbeat.wake_withdrawn") || len(f.queued()) != 0 {
			f.t.Error("release was not committed before withdrawal")
		}
	}
}

func TestFailedReleaseRestart(t *testing.T) {
	inProcesses(t, func(f *runFixture, _ savedFixture) { releaseAfterFailedAttachment(f, false) }, func(f *runFixture, s savedFixture) {
		f.pass(time.Minute)
		if len(f.queued()) != 1 || f.queued()[0].ItemID != s.Wake || f.last().WakeOriginID != s.Wake || f.last().Resolution != "" {
			f.t.Fatal("original wake not retained alone")
		}
	})
}

func TestSavedReleaseRestart(t *testing.T) {
	inProcesses(t, func(f *runFixture, _ savedFixture) { releaseAfterFailedAttachment(f, true) }, func(f *runFixture, s savedFixture) {
		f.pass(time.Minute)
		if len(f.queued()) != 0 || f.last().OccurrenceID != s.Occurrence || f.last().Resolution != seam.HeartbeatResolutionOperatorReleased {
			f.t.Fatal("released wake came back")
		}
	})
}
