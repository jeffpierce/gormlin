package heartbeat

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// runBook drives one five-minute schedule on a clock the test sets.
type runBook struct {
	t     *testing.T
	homes *homes.Homes
	store *Store
	id    seam.OpaqueID
	now   time.Time
	logs  bytes.Buffer
}

const bookOwner = seam.OpaqueID("p")

var bookDestination = seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}

func newRunBook(t *testing.T) *runBook {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b := &runBook{t: t, homes: h, now: time.Date(2026, 12, 10, 16, 30, 0, 0, time.UTC)}
	b.restart()
	item, err := b.store.Create(context.Background(), bookOwner, seam.HeartbeatScheduleCreate{StandingAgentID: "a", Destination: bookDestination,
		IntervalSeconds: 300, Prompt: seam.TextContent("report"), Enabled: true, FirstDueAt: b.now}, 1)
	if err != nil {
		t.Fatal(err)
	}
	b.id = item.ScheduleID
	return b
}

func (b *runBook) restart() { b.store = NewStore(b.homes, slog.New(slog.NewTextHandler(&b.logs, nil))) }

// claim tries to claim the due at the clock's time.
func (b *runBook) claim(cause string) (seam.HeartbeatOccurrence, bool) {
	b.t.Helper()
	r, err := b.store.ClaimDue(context.Background(), bookOwner, seam.HeartbeatScheduleClaim{CommandID: "k", ScheduleID: b.id, Now: b.now,
		CurrentDestination: bookDestination, QualifiedConfigRevision: 1, QualificationCause: cause})
	if err != nil {
		b.t.Fatal(err)
	}
	if !r.Claimed {
		return seam.HeartbeatOccurrence{}, false
	}
	return *r.Occurrence, true
}

// run claims the current due, queues it, ends it (unless how is empty), and
// moves the clock to the next due.
func (b *runBook) run(how seam.HeartbeatResolution, cause string) seam.HeartbeatOccurrence {
	b.t.Helper()
	o, ok := b.claim("")
	if !ok {
		b.t.Fatal("the due run was not claimed")
	}
	if _, err := b.store.AttachOccurrence(context.Background(), bookOwner, o.OccurrenceID, "w-"+o.OccurrenceID); err != nil {
		b.t.Fatal(err)
	}
	if how != "" {
		b.resolve(o, how, cause)
	}
	b.now = b.now.Add(5 * time.Minute)
	return o
}

func (b *runBook) resolve(o seam.HeartbeatOccurrence, how seam.HeartbeatResolution, cause string) {
	b.t.Helper()
	if _, err := b.store.ResolveOccurrence(context.Background(), bookOwner, seam.HeartbeatOccurrenceResolution{CommandID: seam.NewOpaqueID(), OccurrenceID: o.OccurrenceID,
		Resolution: how, ReferenceID: "r", HoldReason: cause}); err != nil {
		b.t.Fatal(err)
	}
}

func (b *runBook) schedule() seam.HeartbeatSchedule {
	b.t.Helper()
	item, err := b.store.Read(context.Background(), bookOwner, b.id)
	if err != nil {
		b.t.Fatal(err)
	}
	return item
}

// Three daily reports were lost because an ended run kept its schedule's later
// dues from being claimed. Only a run that can still run may do that.
func TestOnlyARunThatCanStillRunBlocksTheNextDue(t *testing.T) {
	for _, how := range []seam.HeartbeatResolution{seam.HeartbeatResolutionCompleted, seam.HeartbeatResolutionFailed, seam.HeartbeatResolutionHeld,
		seam.HeartbeatResolutionInterrupted, seam.HeartbeatResolutionCancelled} {
		t.Run(string(how), func(t *testing.T) {
			b := newRunBook(t)
			b.run(how, "cause")
			if due, _, err := b.store.NextWake(context.Background(), bookOwner); err != nil || !due.Equal(b.now) {
				t.Fatalf("the scheduler waits for %v (%v), want the next due %v", due, err, b.now)
			}
			if _, ok := b.claim(""); !ok {
				t.Fatalf("a run that ended %s blocked the next due", how)
			}
		})
	}
	t.Run("held at its claim", func(t *testing.T) {
		b := newRunBook(t)
		b.claim("destination_changed")
		b.now = b.now.Add(5 * time.Minute)
		if _, ok := b.claim(""); !ok {
			t.Fatal("a run held at its claim blocked the next due")
		}
	})
	t.Run("claimed and waiting to be queued", func(t *testing.T) {
		b := newRunBook(t)
		b.claim("")
		b.now = b.now.Add(5 * time.Minute)
		if _, ok := b.claim(""); ok {
			t.Fatal("a second run was claimed beside one that waits to be queued")
		}
	})
	t.Run("queued or running", func(t *testing.T) {
		b := newRunBook(t)
		b.run("", "")
		if _, ok := b.claim(""); ok {
			t.Fatal("a second run was claimed beside a queued or running one")
		}
	})
}

// A run claimed before a restart and never queued goes on being queued. One
// that was queued stays open and restored, however often the app restarts, for
// the scheduler to read its inbox item; it blocks the next due until then.
func TestARestartEndsNoRunByItself(t *testing.T) {
	b := newRunBook(t)
	o, _ := b.claim("")
	b.restart()
	b.schedule()
	got, err := b.store.ReadOccurrence(context.Background(), bookOwner, o.OccurrenceID)
	if err != nil || RunEnded(got) || !got.CreatedAt.Equal(b.now) || got.Prompt.Blocks[0].Text != "report" || b.store.RestoredOccurrence(bookOwner, o.OccurrenceID) {
		t.Fatalf("the unqueued run after a restart = %+v, %v; want it pending with its claim time and prompt", got, err)
	}
	if _, err = b.store.AttachOccurrence(context.Background(), bookOwner, o.OccurrenceID, "w"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		b.restart()
		b.schedule()
		got, err = b.store.ReadOccurrence(context.Background(), bookOwner, o.OccurrenceID)
		if err != nil || RunEnded(got) || got.WakeOriginID != "w" || !b.store.RestoredOccurrence(bookOwner, o.OccurrenceID) {
			t.Fatalf("the queued run after a restart = %+v, %v; want it open", got, err)
		}
		if _, ok := b.claim(""); ok {
			t.Fatal("a second run was claimed beside the one queued before the restart")
		}
	}
	if strings.Contains(b.logs.String(), "level=WARN") || b.schedule().BadRun != nil {
		t.Fatalf("a restart alone made a bad run:\n%s", b.logs.String())
	}
}

// The panel and the alert read the saved bad run: it names one streak however
// many runs follow, stays while a newer run waits, and ends with a good run.
func TestBadRunLastsUntilARunCompletes(t *testing.T) {
	b := newRunBook(t)
	first := b.run(seam.HeartbeatResolutionFailed, "first")
	b.run(seam.HeartbeatResolutionInterrupted, "second")
	third := b.run(seam.HeartbeatResolutionHeld, "third")
	b.run(seam.HeartbeatResolutionCancelled, "cancelled")
	b.restart()
	if got := b.schedule(); got.BadRun == nil || got.BadRun.FirstOccurrenceID != first.OccurrenceID || got.BadRun.OccurrenceID != third.OccurrenceID || got.LastHoldReason != "third" {
		t.Fatalf("after three bad runs, a cancelled one and a restart: %+v reason %q", got.BadRun, got.LastHoldReason)
	}
	if n := strings.Count(b.logs.String(), "msg=heartbeat.run_ended_badly"); n != 3 {
		t.Fatalf("%d warnings for three bad runs", n)
	}
	open := b.run("", "")
	if got := b.schedule(); got.LastHoldReason != "third" {
		t.Fatalf("a queued run hid the last bad run's reason: %q", got.LastHoldReason)
	}
	b.resolve(open, seam.HeartbeatResolutionCompleted, "")
	if got := b.schedule(); got.BadRun != nil || got.LastHoldReason != "" {
		t.Fatalf("a completed run left the bad run %+v", got.BadRun)
	}
	b.run(seam.HeartbeatResolutionCancelled, "cancelled")
	if got := b.schedule(); got.BadRun != nil {
		t.Fatalf("a cancelled run is shown as a bad one: %+v", got.BadRun)
	}
	next := b.run(seam.HeartbeatResolutionFailed, "fourth")
	if got := b.schedule(); got.BadRun == nil || got.BadRun.FirstOccurrenceID != next.OccurrenceID {
		t.Fatalf("a bad run after a good one = %+v, want a new streak", got.BadRun)
	}
}

// Releasing an older run clears what it left behind and touches nothing of the
// newer run beside it.
func TestReleaseOfAnOldRunLeavesTheNewerOneAlone(t *testing.T) {
	b := newRunBook(t)
	old := b.run(seam.HeartbeatResolutionFailed, "old")
	newer := b.run("", "")
	before := b.schedule()
	b.resolve(old, seam.HeartbeatResolutionOperatorReleased, "operator_terminal_release")
	after := b.schedule()
	if after.BadRun != nil || after.LastHoldReason != "" {
		t.Fatalf("the released run is still shown: %+v", after.BadRun)
	}
	if after.LastOccurrenceID != newer.OccurrenceID || after.LastResolution != "" || !after.NextDueAt.Equal(before.NextDueAt) || after.LastDueSequence != before.LastDueSequence {
		t.Fatalf("releasing an old run changed the schedule: %+v then %+v", before, after)
	}
	if _, ok := b.claim(""); ok {
		t.Fatal("releasing an old run let a second run start beside the newer one")
	}
}
