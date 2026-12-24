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

// retarget saves the schedule with another destination and the same timing.
func (f *runFixture) retarget(to seam.ConversationCoordinate) {
	f.t.Helper()
	s := f.schedule()
	if _, err := f.service.Store.Update(context.Background(), f.chat.Endpoint.PrincipalID, seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID,
		Destination: to, IntervalSeconds: s.IntervalSeconds, Trigger: s.Trigger, Prompt: s.Prompt, Enabled: true}, 1); err != nil {
		f.t.Fatal(err)
	}
}

// watch turns the hourly schedule into one that skips changes while busy.
func (f *runFixture) watch() {
	f.t.Helper()
	s := f.schedule()
	saved, err := f.service.Store.Update(context.Background(), f.chat.Endpoint.PrincipalID, seam.HeartbeatScheduleUpdate{CommandID: seam.NewOpaqueID(), ScheduleID: f.id, StandingAgentID: s.StandingAgentID,
		Destination: s.Destination, Prompt: s.Prompt, Enabled: true,
		Trigger: &seam.HeartbeatTrigger{Kind: seam.HeartbeatTriggerMCPResource, Server: "srv", URI: "x://r", WhileBusy: seam.HeartbeatWhileBusyDrop}}, 1)
	if err != nil || !saved.NextDueAt.IsZero() {
		f.t.Fatalf("watch: due=%v err=%v", saved.NextDueAt, err)
	}
}

// notice reports one change, which must make the watch due, and moves the
// clock to it: a notice is stamped with the real clock.
func (f *runFixture) notice() {
	f.t.Helper()
	r, err := f.service.Store.Fire(context.Background(), f.chat.Endpoint.PrincipalID, seam.MCPResourceUpdate{Server: "srv", URI: "x://r"}, nil)
	if err != nil || len(r.Entries) != 1 || r.Entries[0].Outcome != seam.HeartbeatFireFired {
		f.t.Fatalf("notice: %+v err=%v", r, err)
	}
	f.now = f.schedule().NextDueAt
}

func failAdmission(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error) {
	return seam.WakeAdmission{}, context.DeadlineExceeded
}

func TestAWatchWhoseConversationIsGoneEndsItsRunAndHearsTheNextNotice(t *testing.T) {
	f := newRunFixture(t)
	f.watch()
	home := f.schedule().Destination
	gone := home
	gone.ConversationID = seam.NewOpaqueID()
	f.retarget(gone)
	for sequence := int64(1); sequence <= 2; sequence++ {
		f.notice()
		f.pass(0)
		o := f.last()
		if o.DueSequence != sequence || o.Resolution != seam.HeartbeatResolutionHeld || !strings.HasPrefix(o.HoldReason, "destination_unavailable") {
			t.Fatalf("notice %d with no conversation: %+v", sequence, o)
		}
		if len(f.service.ScheduleAlerts(context.Background())) != 1 {
			t.Fatalf("notice %d raised no alert", sequence)
		}
	}
	f.retarget(home)
	f.notice()
	f.pass(0)
	if items, o := f.queued(), f.last(); len(items) != 1 || o.DueSequence != 3 || o.WakeOriginID != items[0].ItemID {
		t.Fatalf("after the conversation was set again: inbox=%+v run=%+v", items, o)
	}
}

func TestTheNextNoticeReplacesAWatchRunThatCannotBeQueued(t *testing.T) {
	f := newRunFixture(t)
	f.watch()
	f.service.admitWake = failAdmission
	f.notice()
	f.pass(0)
	first := f.last()
	if heartbeat.RunEnded(first) || first.WakeOriginID != "" {
		t.Fatalf("a try that may still work ended the run: %+v", first)
	}
	f.notice()
	f.pass(0)
	if o := f.last(); o.OccurrenceID != first.OccurrenceID || o.Resolution != seam.HeartbeatResolutionHeld || !strings.HasPrefix(o.HoldReason, "wake_admission_failed") {
		t.Fatalf("at the next notice: %+v", o)
	}
	f.service.admitWake = f.inbox.AdmitInboxWake
	f.pass(time.Second)
	if items, o := f.queued(), f.last(); len(items) != 1 || o.DueSequence != 2 || o.WakeOriginID != items[0].ItemID {
		t.Fatalf("the next notice's run: inbox=%+v run=%+v", items, o)
	}
}

// otherChat is a second conversation of the same agent.
func (f *runFixture) otherChat() seam.ConversationCoordinate {
	f.t.Helper()
	ctx := context.Background()
	made, err := f.inbox.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.chat.Endpoint}})
	if err != nil {
		f.t.Fatal(err)
	}
	to, err := f.inbox.ReadConversationCoordinate(ctx, made.Conversation.ConversationID)
	if err != nil {
		f.t.Fatal(err)
	}
	return to
}

func TestADestinationChangeEndsTheUnqueuedRun(t *testing.T) {
	f := newRunFixture(t)
	ctx := context.Background()
	f.service.admitWake = failAdmission
	f.pass(0)
	stale := f.last()
	to := f.otherChat()
	f.retarget(to)
	f.service.admitWake = f.inbox.AdmitInboxWake
	f.pass(time.Minute)
	if o := f.last(); o.OccurrenceID != stale.OccurrenceID || o.Resolution != seam.HeartbeatResolutionHeld || o.HoldReason != destinationChanged || len(f.queued()) != 0 {
		t.Fatalf("the run for the old conversation: %+v, inbox=%+v", o, f.queued())
	}
	if len(f.service.ScheduleAlerts(ctx)) != 1 {
		t.Fatal("the ended run raised no alert")
	}
	f.pass(f.schedule().NextDueAt.Sub(f.now))
	items, err := f.inbox.PrepareInboxStart(ctx, to.ConversationID)
	if err != nil || len(items) != 1 || len(f.queued()) != 0 || f.last().WakeOriginID != items[0].ItemID {
		t.Fatalf("the next run: new inbox=%+v old inbox=%+v err=%v", items, f.queued(), err)
	}
}

// The inbox took the run although its admission failed: it is queued work,
// which a destination change leaves where it is.
func TestADestinationChangeKeepsARunTheInboxAlreadyHas(t *testing.T) {
	f := newRunFixture(t)
	unattached(f, savedFixture{})
	f.retarget(f.otherChat())
	f.pass(time.Minute)
	if items, o := f.queued(), f.last(); heartbeat.RunEnded(o) || len(items) != 1 || o.WakeOriginID != items[0].ItemID {
		t.Fatalf("a run already in the old inbox: %+v, inbox=%+v", o, items)
	}
}
