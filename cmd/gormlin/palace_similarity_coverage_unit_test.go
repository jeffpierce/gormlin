package main

// palace_similarity_coverage_unit_test.go — the decorator's one-event contract.
//
// Both operator consumers of a Palace similarity neighbors read — the window
// bridge route (bridge.Deps.PalaceSimilarity) and the palace_similarity agent
// tool — call the one similarityCoverageReader composePalaceSimilarity installs.
// The review of PR #16 required that reader to observe the FINAL decorated
// result once per operator read, with the decorator's own stamp-join retries
// counted as service_reads rather than as separate reads.
//
// This drives that real reader over the real palacestore.SimilarityService and a
// scripted coverage projection. It is package evidence for the one-event
// contract, not a production witness: no bridge route and no tool call runs here.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitLogs captures JSON slog lines so the one unit event of a read can be read
// back the way an operator reads it.
type unitLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *unitLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *unitLogs) events(t *testing.T, kind string) []map[string]any {
	t.Helper()
	l.mu.Lock()
	raw := l.buf.String()
	l.mu.Unlock()
	var out []map[string]any
	for _, line := range bytes.Split([]byte(raw), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("log line is not JSON: %v: %s", err, line)
		}
		if rec["msg"] == diag.UnitEventMessage && rec[seam.KeyUnitKind] == kind {
			out = append(out, rec)
		}
	}
	return out
}

func unitField(rec map[string]any, group, name string) any {
	if g, ok := rec[group].(map[string]any); ok {
		return g[name]
	}
	return nil
}

// recordingSimilarity is the real service, remembered: the coverage script derives
// its matching snapshot from the reply the service just served.
type recordingSimilarity struct {
	inner seam.PalaceSimilarityService
	last  seam.PalaceSimilarityNeighborsReply
	calls int
}

func (r *recordingSimilarity) SimilarityNeighbors(ctx context.Context,
	in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	r.calls++
	reply, err := r.inner.SimilarityNeighbors(ctx, in)
	if err == nil {
		r.last = reply
	}
	return reply, err
}

func (r *recordingSimilarity) SimilarityStats(ctx context.Context,
	in seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	return r.inner.SimilarityStats(ctx, in)
}

// scriptedCoverage stands in for the index-coverage projection; its answer is
// built from the similarity reply that is already known to the caller.
type scriptedCoverage func() (seam.PalaceIndexCoverageReply, error)

func (f scriptedCoverage) ReadIndexCoverage(context.Context,
	seam.PalaceIndexCoverageQuery) (seam.PalaceIndexCoverageReply, error) {
	return f()
}

// coverageFor mirrors a similarity reply into the coverage reply that MATCHES it,
// with sequenceDelta making it a different snapshot when non-zero.
func coverageFor(reply seam.PalaceSimilarityNeighborsReply, sequenceDelta uint64) seam.PalaceIndexCoverageReply {
	return seam.PalaceIndexCoverageReply{
		Database: reply.Database, State: reply.State,
		Generation: seam.PalaceIndexCoverageGeneration{Sequence: reply.Generation.Sequence + sequenceDelta,
			Digest: reply.Generation.Digest, GraphRevision: reply.Generation.GraphRevision},
		Cohort: seam.PalaceIndexCoverageCohort{Model: reply.Cohort.Model, InputScheme: reply.Cohort.InputScheme,
			ModelDigest: reply.Cohort.ModelDigest, Dimensions: reply.Cohort.Dimensions},
		ConfigRevision: reply.ConfigRevision, PinStatus: "verified",
		Memories: 130, Archived: 4, EmbeddedArchived: 2, Embedded: 113, LegacyUnrecorded: 6,
		OtherCohorts: []seam.PalaceIndexCoverageOtherCohort{{
			PalaceIndexCoverageCohort: seam.PalaceIndexCoverageCohort{Model: "mxbai",
				InputScheme: "subject+content", ModelDigest: "sha256:bb22", Dimensions: 1024},
			Memories: 9, Archived: 1}},
	}
}

// coverageFixture is the reader assembled as composition assembles it, over a
// real Store and SimilarityService, beside one saved source memory.
type coverageFixture struct {
	reader   *similarityCoverageReader
	recorder *recordingSimilarity
	logs     *unitLogs
	sourceID int64
}

func newCoverageFixture(t *testing.T,
	script func(*recordingSimilarity) seam.PalaceIndexCoverageService) *coverageFixture {
	t.Helper()
	f := &coverageFixture{logs: new(unitLogs)}
	log := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: diag.LevelTrace}))
	store, err := palacestore.Open(context.Background(), t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cohort := palacestore.VectorCohort{Model: "nomic", InputScheme: "subject+content",
		ModelDigest: "sha256:cc33", Dimensions: 768}
	projection := palacestore.NewSimilarityProjection(store, nil,
		func(context.Context) (palacestore.VectorCohort, error) { return cohort, nil }, log)
	t.Cleanup(func() { _ = projection.Close() })
	f.recorder = &recordingSimilarity{inner: palacestore.NewSimilarityService(store, projection)}
	f.reader = &similarityCoverageReader{inner: f.recorder, coverage: script(f.recorder), log: log}
	receipt, err := store.MutateMemory(context.Background(), seam.PalaceMemoryMutation{
		CommandID: "save-source", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "source", Content: "source content"}})
	if err != nil {
		t.Fatalf("save source memory: %v", err)
	}
	f.sourceID = receipt.Memory.ID
	return f
}

func (f *coverageFixture) onlyNeighborsEvent(t *testing.T) map[string]any {
	t.Helper()
	events := f.logs.events(t, "palace.similarity.neighbors")
	if len(events) != 1 {
		t.Fatalf("neighbors events = %d, want exactly 1 for one operator read:\n%v", len(events), events)
	}
	return events[0]
}

// One operator read writes exactly one palace.similarity.neighbors event, and it
// names the FINAL decorated result: the retried read's coverage counts on
// success, the coverage refusal (not the served inner reply) on refusal, and the
// caller's cancellation. service_reads counts the decorator's inner attempts.
func TestCoverageReaderWritesOneNeighborsEventForTheFinalResult(t *testing.T) {
	t.Run("stamped retry served", func(t *testing.T) {
		var f *coverageFixture
		reads := 0
		f = newCoverageFixture(t, func(r *recordingSimilarity) seam.PalaceIndexCoverageService {
			return scriptedCoverage(func() (seam.PalaceIndexCoverageReply, error) {
				reads++
				delta := uint64(0)
				if reads == 1 {
					delta = 1 // the stamped snapshot differs; the retry must agree
				}
				return coverageFor(r.last, delta), nil
			})
		})
		reply, err := f.reader.SimilarityNeighbors(context.Background(),
			seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: f.sourceID,
				Freshness: seam.PalaceSimilarityFreshnessStamped})
		if err != nil {
			t.Fatalf("the decorated read refused: %v", err)
		}
		if reply.CohortMemories == nil || *reply.CohortMemories != 113 || reply.CohortArchived == nil || *reply.CohortArchived != 2 ||
			reply.UnrecordedProvenance == nil || *reply.UnrecordedProvenance != 6 || len(reply.OtherCohorts) != 1 || reply.CoverageStamp == nil {
			t.Fatalf("the final reply lost the coverage fields: %+v", reply)
		}
		if f.recorder.calls != 2 {
			t.Fatalf("inner service reads = %d, want 2 (stamped, then current)", f.recorder.calls)
		}
		ev := f.onlyNeighborsEvent(t)
		if ev[seam.KeyOutcome] != string(seam.UnitOutcomeCompleted) ||
			unitField(ev, "counts", "service_reads") != float64(2) {
			t.Fatalf("success event = %v, want completed with service_reads=2", ev)
		}
		if unitField(ev, "fields", "freshness") != string(seam.PalaceSimilarityFreshnessStamped) {
			t.Fatalf("event freshness = %v, want the operator's stamped request",
				unitField(ev, "fields", "freshness"))
		}
		if ev[seam.KeyEffectState] != string(seam.EffectObserved) {
			t.Fatalf("success effect = %v, want observed", ev[seam.KeyEffectState])
		}
	})

	t.Run("coverage refusal", func(t *testing.T) {
		refusal := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
			Message:         "The named Palace database is unavailable.",
			UnderlyingCause: seam.UnderlyingCause{Source: "palace.index", Type: "projection_unavailable"}}
		f := newCoverageFixture(t, func(*recordingSimilarity) seam.PalaceIndexCoverageService {
			return scriptedCoverage(func() (seam.PalaceIndexCoverageReply, error) {
				return seam.PalaceIndexCoverageReply{}, refusal
			})
		})
		reply, err := f.reader.SimilarityNeighbors(context.Background(),
			seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: f.sourceID})
		if err == nil || reply.Total != 0 || reply.Database != "" {
			t.Fatalf("a failed coverage read was rendered as a reply: %+v, %v", reply, err)
		}
		ev := f.onlyNeighborsEvent(t)
		if ev[seam.KeyOutcome] != string(seam.UnitOutcomeRefused) ||
			ev[seam.KeyEffectState] != string(seam.EffectNone) {
			t.Fatalf("refusal event = %v, want refused/none", ev)
		}
		if code := unitField(ev, "cause", "code"); code != string(seam.CodeRouteUnavailable) {
			t.Fatalf("refusal cause code = %v, want %s", code, seam.CodeRouteUnavailable)
		}
	})

	t.Run("cancellation", func(t *testing.T) {
		f := newCoverageFixture(t, func(*recordingSimilarity) seam.PalaceIndexCoverageService {
			return scriptedCoverage(func() (seam.PalaceIndexCoverageReply, error) {
				t.Fatal("a cancelled read still asked coverage")
				return seam.PalaceIndexCoverageReply{}, nil
			})
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := f.reader.SimilarityNeighbors(ctx,
			seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: f.sourceID}); err == nil {
			t.Fatal("a cancelled read returned a reply")
		}
		ev := f.onlyNeighborsEvent(t)
		if ev[seam.KeyOutcome] != string(seam.UnitOutcomeCancelled) {
			t.Fatalf("cancelled event = %v, want outcome cancelled", ev)
		}
	})
}
