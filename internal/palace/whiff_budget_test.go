package palace

// whiff_budget_test.go — targeted regression support for the automatic
// whiff's three expensive failures: a whiff that ran for tens of seconds
// before a message could be sent, a whiff that threw away every candidate of
// a database because an agent wrote a memory while it ran, and a long message
// whose recall was refused outright.

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// writeAfterAcquire is the Store with one change: right after it hands a run
// its Views it commits a write, so the database's Generation is guaranteed to
// have moved while that run is still reading.
type writeAfterAcquire struct {
	*Store
	write    func()
	acquired []Generation
}

func (s *writeAfterAcquire) AcquireViews(ctx context.Context, databases []string) (ViewSet, error) {
	set, err := s.Store.AcquireViews(ctx, databases)
	if err == nil {
		s.acquired = set.Generations()
	}
	s.write()
	return set, err
}

// whiffDoneLine is the whiff's one unit event, at whatever level it was
// written (INFO, or WARN when the run lost context).
func whiffDoneLine(t *testing.T, f *whiffFixture) whiffLogRecord {
	t.Helper()
	var lines []whiffLogRecord
	for _, record := range f.logs.matching(nil, diag.UnitEventMessage) {
		if record.attrs["unit_kind"] == whiffUnitKind {
			lines = append(lines, record)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("whiff unit events = %d, want exactly one per whiff", len(lines))
	}
	return lines[0]
}

// TestWhiffKeepsCandidatesWithinBudgetWhileAWriterCommits is the event that
// produced 162 warnings in twelve seconds: agents writing memories while the
// whiff ran. The whiff must finish inside its budget, return candidates from
// the database being written, and not be marked degraded.
func TestWhiffKeepsCandidatesWithinBudgetWhileAWriterCommits(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"compositor frame budget", "we raised compositor_frame_budget after the vsync stalls in the rendering pipeline"},
		{"rendering pipeline frame drops", "compositor_frame_budget decides when the rendering pipeline drops a frame"},
	}, 150)
	owner := NewIndexService(context.Background(), f.store) // embeds what the writer saves, as the app does
	t.Cleanup(func() { _ = owner.Close() })
	stop, stopped := make(chan struct{}), make(chan struct{})
	var commits atomic.Int64
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			f.write(t, 0, fmt.Sprintf("agent finding %d", i), "an agent writes a finding while the person types", "")
			commits.Add(1)
		}
	}()
	source := &writeAfterAcquire{Store: f.store, write: func() {
		f.write(t, 0, "written during the whiff", "a memory that lands after the whiff took its views", "")
	}}
	f.logs.reset()
	started := time.Now()
	observation := f.pipeline(source, f.recall).Run(context.Background(),
		"why did we raise compositor_frame_budget for the rendering pipeline", "")
	elapsed := time.Since(started)
	close(stop)
	<-stopped

	if observation.Degraded {
		t.Fatalf("whiff degraded (%s) while a writer committed; decisions=%v", observation.DegradedCause, observation.Decisions)
	}
	if len(observation.Payload.Hits) == 0 {
		t.Fatalf("no hits while a writer committed %d memories; considered=%d", commits.Load(), observation.Considered)
	}
	for _, hit := range observation.Payload.Hits {
		if hit.Database != "main" {
			t.Fatalf("hit from %q, want the written database", hit.Database)
		}
	}
	if elapsed > WhiffBudget {
		t.Fatalf("whiff took %s, over its %s budget", elapsed, WhiffBudget)
	}
	current, err := f.store.CurrentGeneration(context.Background(), "main")
	if err != nil || len(source.acquired) != 1 || current.Sequence <= source.acquired[0].Sequence {
		t.Fatalf("generation did not move during the whiff: acquired=%v current=%+v err=%v", source.acquired, current, err)
	}
	done := whiffDoneLine(t, f)
	if done.attrs["budget_reached"] != "false" || done.attrs["views"] != "held" || done.attrs["degraded"] != "false" {
		t.Fatalf("whiff done = %s", done)
	}
	for _, record := range f.logs.matching(nil, "") {
		if record.level >= slog.LevelWarn && strings.HasPrefix(record.msg, "whiff") {
			t.Fatalf("whiff warned while a writer committed: %s", record)
		}
	}
	t.Logf("%s (writer committed %d memories while the test ran)", done, commits.Load())
}

// blockingViews holds the run's view acquisition the way a write holding the
// Store does, and reports when the set it finally hands out is released.
type blockingViews struct {
	*Store
	entered  atomic.Bool
	hold     chan struct{}
	released chan struct{}
}

type signalledSet struct {
	ViewSet
	released chan struct{}
}

func (s signalledSet) Release() { s.ViewSet.Release(); close(s.released) }

func (s *blockingViews) AcquireViews(ctx context.Context, databases []string) (ViewSet, error) {
	s.entered.Store(true)
	<-s.hold
	set, err := s.Store.AcquireViews(context.Background(), databases)
	if err != nil {
		return nil, err
	}
	return signalledSet{ViewSet: set, released: s.released}, nil
}

// TestWhiffStopsWaitingOnTheStoreAtItsBudget: a whiff never waits behind a
// Store that is busy past its budget. It returns at the budget, is not marked
// degraded, says so in its one INFO line, and the Views that arrive later are
// released rather than held.
func TestWhiffStopsWaitingOnTheStoreAtItsBudget(t *testing.T) {
	f := newWhiffFixture(t, []whiffFixtureMemory{{"compositor frame budget", "compositor_frame_budget notes"}}, 10)
	source := &blockingViews{Store: f.store, hold: make(chan struct{}), released: make(chan struct{})}
	pipeline := f.pipeline(source, f.recall)
	pipeline.Budget = 1500 * time.Millisecond
	f.logs.reset()
	started := time.Now()
	observation := pipeline.Run(context.Background(), "what is compositor_frame_budget set to now", "")
	elapsed := time.Since(started)
	close(source.hold)
	if !source.entered.Load() {
		t.Fatalf("the whiff never asked for its views; outcome %s", whiffDoneLine(t, f))
	}
	<-source.released

	if elapsed > pipeline.Budget+time.Second {
		t.Fatalf("whiff waited %s behind a busy Store; budget %s", elapsed, pipeline.Budget)
	}
	if observation.Degraded {
		t.Fatalf("a whiff that ended on its budget was marked degraded: %s", observation.DegradedCause)
	}
	if done := whiffDoneLine(t, f); done.attrs["budget_reached"] != "true" || done.attrs["whiff_outcome"] != "budget_reached" ||
		done.attrs["outcome"] != "completed" || done.level != slog.LevelInfo {
		t.Fatalf("whiff done = %s", done)
	}
}

// TestWhiffLongMessageStillStirsMemories: a prose segment longer than recall's
// query limit used to be refused (recall_query_too_long) and contributed
// nothing. Its leading text up to the limit is asked instead.
func TestWhiffLongMessageStillStirsMemories(t *testing.T) {
	const words = "orchard irrigation schedule drip valves pump "
	f := newWhiffFixture(t, []whiffFixtureMemory{
		{"orchard irrigation schedule", strings.Repeat(words, 3)},
	}, 40)
	prompt := "Remind me about the " + strings.Repeat(words, 110)
	if len(prompt) <= 4096 {
		t.Fatalf("prompt is %d bytes; the test needs one longer than the recall query limit", len(prompt))
	}
	f.logs.reset()
	observation := f.pipeline(f.store, f.recall).Run(context.Background(), prompt, "")

	if observation.Degraded {
		t.Fatalf("long message degraded the whiff: %s", observation.DegradedCause)
	}
	if observation.PromptSegments != 1 || observation.Considered == 0 || len(observation.Payload.Hits) == 0 {
		t.Fatalf("segments=%d considered=%d hits=%d; want the one long segment to return candidates",
			observation.PromptSegments, observation.Considered, len(observation.Payload.Hits))
	}
	if got := observation.Payload.Hits[0].Subject; got != "orchard irrigation schedule" {
		t.Fatalf("hit = %q, want the orchard memory", got)
	}
	if query := whiffRecallQuery(prompt); len(query) > 4096 || !strings.HasPrefix(prompt, query) {
		t.Fatalf("bounded query is %d bytes and a prefix=%v", len(query), strings.HasPrefix(prompt, query))
	}
}
