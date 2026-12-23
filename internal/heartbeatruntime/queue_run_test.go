package heartbeatruntime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runFixture is the real scheduler pass over a real inbox, on a clock the test
// sets: the scheduler loop is not started.
type runFixture struct {
	t       *testing.T
	homes   *homes.Homes
	config  *config.Authority
	inbox   *conversation.Store
	service *Service
	chat    seam.AttachmentCoordinate
	id      seam.OpaqueID
	now     time.Time
	logs    bytes.Buffer
}

func newRunFixture(t *testing.T) *runFixture {
	t.Helper()
	f := openRunFixture(t, t.TempDir(), "")
	f.createSchedule()
	return f
}

// openRunFixture opens the data folder with its conversation, or a new one.
func openRunFixture(t *testing.T, root string, chat seam.OpaqueID) *runFixture {
	t.Helper()
	ctx := context.Background()
	f := &runFixture{t: t, now: time.Date(2026, 12, 10, 16, 30, 0, 0, time.UTC)}
	var err error
	if f.homes, err = homestest.Open(t, root, nil); err != nil {
		t.Fatal(err)
	}
	if f.config, err = config.OpenAuthorityWithOptions(ctx, f.homes, config.Defaults().WithDataRoot(root), config.InitialSeedOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.config.Close)
	f.inbox = conversation.NewStore(f.homes, slog.New(slog.NewTextHandler(&f.logs, nil)))
	if err = f.inbox.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	endpoint, err := f.inbox.OpenEndpoint(ctx, seam.NewOpaqueID())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.inbox.CloseEndpoint(ctx, endpoint) })
	f.inbox.SetCurrentEndpoint(endpoint)
	f.inbox.SetStandingAgentAuthority(f.config)
	if chat != "" {
		f.chat = seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: chat}
		f.restart()
		return f
	}
	made, err := f.inbox.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	f.chat = seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: made.Attachment.AttachmentID, AttachmentRevision: made.Attachment.Revision, ConversationID: made.Conversation.ConversationID}
	f.restart()
	return f
}

// createSchedule makes the hourly schedule whose first run is due now.
func (f *runFixture) createSchedule() {
	f.t.Helper()
	ctx := context.Background()
	destination, err := f.inbox.ReadConversationCoordinate(ctx, f.chat.ConversationID)
	if err != nil {
		f.t.Fatal(err)
	}
	item, err := f.service.Store.Create(ctx, f.chat.Endpoint.PrincipalID, seam.HeartbeatScheduleCreate{StandingAgentID: destination.StandingAgentID, Destination: destination,
		IntervalSeconds: 3600, Prompt: seam.TextContent("\nMorning report\nand more"), Enabled: true, FirstDueAt: f.now}, 1)
	if err != nil {
		f.t.Fatal(err)
	}
	f.id = item.ScheduleID
}

// restart is a new process's schedule store and scheduler on the same files.
func (f *runFixture) restart() {
	log := slog.New(slog.NewTextHandler(&f.logs, nil))
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	f.service = &Service{Config: Config{Homes: f.homes, Store: heartbeat.NewStore(f.homes, log), Conversations: f.inbox, Configuration: f.config, Endpoint: f.chat.Endpoint,
		Lifetime: ctx, Logger: log}, cancel: cancel, ownership: make(chan struct{}, 1), admitWake: f.inbox.AdmitInboxWake}
	f.inbox.SetScheduleReleaseReader(f.service.Store.SavedRelease)
}

// pass runs one scheduler pass after the clock moved by d and reports whether
// it asked for a retry.
func (f *runFixture) pass(d time.Duration) bool {
	f.now = f.now.Add(d)
	f.service.failed.Store(false)
	f.service.claimDue(f.now)
	return f.service.failed.Load()
}

func (f *runFixture) schedule() seam.HeartbeatSchedule {
	f.t.Helper()
	item, err := f.service.Store.Read(context.Background(), f.chat.Endpoint.PrincipalID, f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	return item
}

func (f *runFixture) last() seam.HeartbeatOccurrence {
	f.t.Helper()
	o, err := f.service.Store.ReadOccurrence(context.Background(), f.chat.Endpoint.PrincipalID, f.schedule().LastOccurrenceID)
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

func (f *runFixture) queued() []seam.InboxItem {
	f.t.Helper()
	items, err := f.inbox.PrepareInboxStart(context.Background(), f.chat.ConversationID)
	if err != nil {
		f.t.Fatal(err)
	}
	return items
}

func (f *runFixture) end(how seam.HeartbeatResolution, cause string) {
	f.t.Helper()
	if _, err := f.service.Store.ResolveOccurrence(context.Background(), f.chat.Endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: seam.NewOpaqueID(),
		OccurrenceID: f.schedule().LastOccurrenceID, Resolution: how, ReferenceID: "r", HoldReason: cause}); err != nil {
		f.t.Fatal(err)
	}
}

// The first admission fails before the inbox took the run, the second after:
// the third finds the queued wake and the run is in the inbox once.
func TestAnAdmissionThatFailsTwiceQueuesTheRunOnce(t *testing.T) {
	f := newRunFixture(t)
	tries := 0
	f.service.admitWake = func(ctx context.Context, p *conversation.WorkProducer, wake seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		tries++
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < admissionTimeout-time.Second {
			t.Errorf("try %d had until %v, want the admission's own %s", tries, deadline, admissionTimeout)
		}
		switch tries {
		case 1:
			return seam.WakeAdmission{}, context.DeadlineExceeded
		case 2:
			if _, err := f.inbox.AdmitInboxWake(ctx, p, wake); err != nil {
				t.Fatal(err)
			}
			return seam.WakeAdmission{}, context.DeadlineExceeded
		}
		return f.inbox.AdmitInboxWake(ctx, p, wake)
	}
	for try := 1; try <= 2; try++ {
		if !f.pass(time.Second) {
			t.Fatalf("failed try %d was not put on the backoff", try)
		}
		if o := f.last(); heartbeat.RunEnded(o) || o.WakeOriginID != "" {
			t.Fatalf("after failed try %d: %+v", try, o)
		}
	}
	if f.pass(time.Second) {
		t.Fatal("the successful try asked for another")
	}
	f.pass(time.Second)
	items := f.queued()
	if tries != 3 || len(items) != 1 || f.last().WakeOriginID != items[0].ItemID {
		t.Fatalf("tries=%d, inbox=%+v, run=%+v; want the run queued once and recorded", tries, items, f.last())
	}
	if len(f.service.ScheduleAlerts(context.Background())) != 0 {
		t.Fatal("a run that was queued in the end raised an alert")
	}
}

func TestARunNotQueuedInFifteenMinutesEndsAndTheNextOneRuns(t *testing.T) {
	f := newRunFixture(t)
	tries := 0
	f.service.admitWake = func(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		tries++
		return seam.WakeAdmission{}, context.DeadlineExceeded
	}
	f.pass(0)
	f.pass(queueWindow - time.Second)
	if o := f.last(); heartbeat.RunEnded(o) || tries != 2 {
		t.Fatalf("a second before the window ends: tries=%d %+v", tries, o)
	}
	f.pass(time.Second)
	if o := f.last(); o.Resolution != seam.HeartbeatResolutionHeld || o.HoldReason != "wake_admission_failed: context deadline exceeded" || tries != 2 {
		t.Fatalf("at the end of the window: tries=%d %+v", tries, o)
	}
	if n := strings.Count(f.logs.String(), "level=WARN"); n != 1 || !strings.Contains(f.logs.String(), "level=WARN msg=heartbeat.run_ended_badly") {
		t.Fatalf("%d warnings for one bad end:\n%s", n, f.logs.String())
	}
	f.service.admitWake = f.inbox.AdmitInboxWake
	f.pass(time.Hour)
	if items := f.queued(); len(items) != 1 || f.last().DueSequence != 2 {
		t.Fatalf("the next due run: inbox=%+v run=%+v", items, f.last())
	}
}

func TestACauseThatCannotClearEndsTheRunAtOnce(t *testing.T) {
	f := newRunFixture(t)
	f.service.admitWake = func(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		return seam.WakeAdmission{}, seam.TypedError{Code: seam.CodeGenerationStale, Retryability: seam.RetryAfterUserAction, Message: "The conversation changed."}
	}
	if f.pass(0) || f.last().Resolution != seam.HeartbeatResolutionHeld {
		t.Fatalf("a changed destination was kept for a retry: %+v", f.last())
	}
}

func TestARestartGoesOnQueueingInTheTimeThatIsLeft(t *testing.T) {
	f := newRunFixture(t)
	fail := func(context.Context, *conversation.WorkProducer, seam.WakeCreateCommand) (seam.WakeAdmission, error) {
		return seam.WakeAdmission{}, errors.New("not ready")
	}
	f.service.admitWake = fail
	f.pass(0)
	claimed := f.last()
	f.restart()
	f.service.admitWake = fail
	f.pass(10 * time.Minute)
	if o := f.last(); o.OccurrenceID != claimed.OccurrenceID || heartbeat.RunEnded(o) {
		t.Fatalf("ten minutes after the claim: %+v", o)
	}
	f.restart()
	f.pass(4 * time.Minute)
	if items, o := f.queued(), f.last(); len(items) != 1 || o.OccurrenceID != claimed.OccurrenceID || o.WakeOriginID != items[0].ItemID {
		t.Fatalf("the restarted run: inbox=%+v run=%+v", items, o)
	}

	late := newRunFixture(t)
	late.service.admitWake = fail
	late.pass(0)
	late.restart()
	late.pass(queueWindow)
	if o := late.last(); o.Resolution != seam.HeartbeatResolutionHeld || o.HoldReason != "not_queued_before_restart" || len(late.queued()) != 0 {
		t.Fatalf("a restart after the window: %+v", o)
	}
}

func TestAScheduleHasOneAlertUntilARunCompletes(t *testing.T) {
	f := newRunFixture(t)
	alerts := func() []seam.AlertEvent { return f.service.ScheduleAlerts(context.Background()) }
	run := func(how seam.HeartbeatResolution, cause string) {
		f.pass(0)
		f.end(how, cause)
		f.now = f.now.Add(time.Hour)
	}
	run(seam.HeartbeatResolutionCancelled, "cancelled")
	if got := alerts(); len(got) != 0 {
		t.Fatalf("a run the operator cancelled raised %+v", got)
	}
	run(seam.HeartbeatResolutionFailed, "ERR-PROVIDER-REJECTED: The safety filter stopped this reply.")
	first := alerts()
	if len(first) != 1 || first[0].EventKind != seam.AlertScheduleRun || !strings.HasSuffix(first[0].Title, `: "Morning report"`) ||
		first[0].Reason != "The safety filter stopped this reply." || first[0].StandingAgentID != string(f.schedule().StandingAgentID) {
		t.Fatalf("alert after a failed run = %+v", first)
	}
	run(seam.HeartbeatResolutionInterrupted, heartbeat.RestartHoldReason)
	f.restart()
	run(seam.HeartbeatResolutionHeld, "wake_admission_failed: context deadline exceeded")
	if got := alerts(); len(got) != 1 || got[0].ID != first[0].ID || got[0].ObservedAt != first[0].ObservedAt ||
		got[0].Reason != "Gormlin could not put it in the agent's inbox. The last try got no answer in time." {
		t.Fatalf("alerts after three bad runs = %+v, want the first one with the latest cause", got)
	}
	run(seam.HeartbeatResolutionCompleted, "")
	if got := alerts(); len(got) != 0 {
		t.Fatalf("a completed run left %+v", got)
	}
	run(seam.HeartbeatResolutionFailed, "again")
	if got := alerts(); len(got) != 1 || got[0].ID == first[0].ID {
		t.Fatalf("a bad run after a good one = %+v, want a new alert", got)
	}
}
