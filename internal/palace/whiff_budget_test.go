package palace

// whiff_budget_test.go — targeted regression support for the automatic
// whiff's expensive message-path failures: a whiff that threw away every
// candidate of a database because an agent wrote a memory while it ran, a
// whiff whose own deadline cut a slow embedding short so the memories were
// never searched, and a cancelled caller that must still end the run.
//
// The whiff holds no time budget of its own (gormlin_bugs:148, Jeff
// 2026-11-27): an embedding request is bounded by the operator's
// memory_embedding_timeout where the request is made, and by nothing a caller
// wraps around the run. Waiting is not a fault.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

// slowWhiffOllama delays every embedding request the way a model that must
// load before it embeds does. It stops waiting when the caller's context ends
// or the test closes stop, so cleanup does not outlive the test.
func slowWhiffOllama(delay time.Duration, stop <-chan struct{}) http.Handler {
	inner := whiffFixtureOllama()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/embed" {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			case <-stop:
				return
			}
		}
		inner.ServeHTTP(w, r)
	})
}

func whiffDoneLine(t *testing.T, f *whiffFixture) whiffLogRecord {
	t.Helper()
	info := slog.LevelInfo
	lines := f.logs.matching(&info, "whiff done")
	if len(lines) != 1 {
		t.Fatalf("whiff done lines = %d, want exactly one per whiff", len(lines))
	}
	return lines[0]
}

// TestWhiffKeepsCandidatesWhileAWriterCommits is the event that produced 162
// warnings in twelve seconds: agents writing memories while the whiff ran. The
// whiff must return candidates from the database being written and not be
// marked degraded.
func TestWhiffKeepsCandidatesWhileAWriterCommits(t *testing.T) {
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
	observation := f.pipeline(source, f.recall).Run(context.Background(),
		"why did we raise compositor_frame_budget for the rendering pipeline", "")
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
	current, err := f.store.CurrentGeneration(context.Background(), "main")
	if err != nil || len(source.acquired) != 1 || current.Sequence <= source.acquired[0].Sequence {
		t.Fatalf("generation did not move during the whiff: acquired=%v current=%+v err=%v", source.acquired, current, err)
	}
	done := whiffDoneLine(t, f)
	if done.attrs["outcome"] != "completed" || done.attrs["views"] != "held" || done.attrs["degraded"] != "false" {
		t.Fatalf("whiff done = %s", done)
	}
	if _, reported := done.attrs["budget_ms"]; reported {
		t.Fatalf("whiff done still reports a budget: %s", done)
	}
	for _, record := range f.logs.matching(nil, "") {
		if record.level >= slog.LevelWarn && strings.HasPrefix(record.msg, "whiff") {
			t.Fatalf("whiff warned while a writer committed: %s", record)
		}
	}
	t.Logf("%s (writer committed %d memories while the test ran)", done, commits.Load())
}

// TestWhiffWaitsForASlowEmbedding is the reported failure: the embedding took
// longer than three seconds, the whiff's own three-second budget cut the
// request, and the message's memories were never searched. The run must wait
// for the embedding, return its hits, and say at INFO how long the message
// waited and on which stage.
func TestWhiffWaitsForASlowEmbedding(t *testing.T) {
	const delay = 5 * time.Second
	stop := make(chan struct{})
	defer close(stop)
	f := newWhiffFixtureOllama(t, []whiffFixtureMemory{
		{"compositor frame budget", "we raised compositor_frame_budget after the vsync stalls in the rendering pipeline"},
	}, 10, slowWhiffOllama(delay, stop))
	f.logs.reset()
	started := time.Now()
	observation := f.pipeline(f.store, f.recall).Run(context.Background(),
		"why did we raise compositor_frame_budget for the rendering pipeline", "")
	elapsed := time.Since(started)

	if elapsed < delay {
		t.Fatalf("whiff returned in %s, before the %s embedding could finish", elapsed, delay)
	}
	if observation.Degraded {
		t.Fatalf("a slow embedding degraded the whiff: %s", observation.DegradedCause)
	}
	if len(observation.Payload.Hits) == 0 {
		t.Fatalf("slow embedding returned no hits; considered=%d segments=%d", observation.Considered, observation.PromptSegments)
	}
	done := whiffDoneLine(t, f)
	if done.attrs["outcome"] != "completed" || done.attrs["degraded"] != "false" {
		t.Fatalf("whiff done = %s", done)
	}
	if _, reported := done.attrs["budget_ms"]; reported {
		t.Fatalf("whiff done still reports a budget: %s", done)
	}
	if _, reported := done.attrs["budget_reached"]; reported {
		t.Fatalf("whiff done still reports budget_reached: %s", done)
	}
	info := slog.LevelInfo
	slow := f.logs.matching(&info, "whiff waited on a slow stage")
	if len(slow) != 1 {
		t.Fatalf("slow-stage lines = %d, want exactly one: %v", len(slow), slow)
	}
	if slow[0].attrs["stage"] == "" || slow[0].attrs["stage_ms"] == "" || slow[0].attrs["elapsed_ms"] == "" {
		t.Fatalf("slow-stage line does not name the stage and the wait: %s", slow[0])
	}
	t.Logf("the slow stage the message waited on: %s", slow[0])
}

// TestWhiffStopsWhenTheCallerCancels pins the other end of the contract: with
// no budget of its own, only the caller's cancellation ends a run. It returns
// promptly, reports cancelled rather than an embedding failure, and packs
// nothing.
func TestWhiffStopsWhenTheCallerCancels(t *testing.T) {
	stop := make(chan struct{})
	f := newWhiffFixtureOllama(t, []whiffFixtureMemory{
		{"compositor frame budget", "compositor_frame_budget notes"},
	}, 10, slowWhiffOllama(30*time.Second, stop))
	// Runs before the fixture's server.Close (LIFO): an aborted request's
	// handler would otherwise keep the fake embedder busy until the test ends.
	t.Cleanup(func() { close(stop) })
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(250 * time.Millisecond)
		cancel()
	}()
	f.logs.reset()
	started := time.Now()
	observation := f.pipeline(f.store, f.recall).Run(ctx, "what is compositor_frame_budget set to now", "")
	elapsed := time.Since(started)
	t.Logf("the cancelled whiff returned in %s", elapsed)

	if elapsed > 5*time.Second {
		t.Fatalf("a cancelled whiff took %s to return", elapsed)
	}
	if !observation.Degraded || observation.DegradedCause != "cancelled" {
		t.Fatalf("cancelled whiff degraded=%v cause=%q, want the caller's cancellation", observation.Degraded, observation.DegradedCause)
	}
	if len(observation.Payload.Hits) != 0 {
		t.Fatalf("a cancelled whiff packed %d hits", len(observation.Payload.Hits))
	}
	done := whiffDoneLine(t, f)
	if done.attrs["outcome"] != "cancelled" {
		t.Fatalf("whiff done = %s, want outcome cancelled", done)
	}
	for _, record := range f.logs.matching(nil, "") {
		if record.level >= slog.LevelWarn && strings.HasPrefix(record.msg, "whiff") {
			t.Fatalf("cancelled whiff warned: %s", record)
		}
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
