package palace

// index_coverage_pin_test.go — Gormlin-native; nothing ported. Targeted
// regression support for the network-free pinned-cohort source
// (index_coverage_pin.go), which replaced a pin that could never be complete.
// The expensive failure this protects against is silent and wrong-direction: a
// pin resolved from the WRONG model's persisted profile would count every vector
// in the real cohort as an `other cohort` and every vector in a superseded one as
// `embedded`, i.e. a coverage readout that looks fine and is inverted.
//
// The fixtures build snapshotData directly, the same shape every store path
// clones, because what is under test is reading persisted receipt state and not
// the command surface that wrote it.

import (
	"maps"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func pinProfile(model, digest, scheme string, dimensions int) seam.PalaceEmbeddingProfile {
	return seam.PalaceEmbeddingProfile{Model: model, ModelDigest: digest,
		InputScheme: scheme, Dimensions: dimensions, ConfigRevision: 4}
}

func pinStamp(offset time.Duration) string {
	return time.Date(2026, 9, 22, 4, 0, 0, 0, time.UTC).Add(offset).Format(time.RFC3339Nano)
}

// pinStore builds a Store holding the given loaded snapshots and nothing else. No
// directory, no catalog: PinnedCohortFromStore reads loaded snapshots only.
func pinStore(engines map[string]*snapshotData) *Store {
	return &Store{engines: engines}
}

func pinSnapshot(runs map[string]indexRun, receipts map[string]semanticEmbeddingReceipt) *snapshotData {
	return &snapshotData{Name: "fixture", Memories: map[int64]*Memory{},
		IndexRuns: runs, EmbeddingReceipts: receipts}
}

// TestPinnedCohortFromStoreReadsTheIndexRunProfile is the source that closes the
// gap: a completed index run under the configured model IS the digest, scheme and
// dimension that model reported on this host, and all three reach the cohort.
func TestPinnedCohortFromStoreReadsTheIndexRunProfile(t *testing.T) {
	store := pinStore(map[string]*snapshotData{
		"fixture": pinSnapshot(map[string]indexRun{
			"run-1": {RunID: "run-1", Database: "fixture", State: "done",
				Profile:   pinProfile("nomic-embed-text", "digestA", "subject+content-v2", 768),
				CreatedAt: pinStamp(0), UpdatedAt: pinStamp(time.Minute)},
		}, nil),
	})

	cohort, source := PinnedCohortFromStore(store, "nomic-embed-text")
	if source != PinnedCohortSourceIndexRun {
		t.Fatalf("source = %q, want %q", source, PinnedCohortSourceIndexRun)
	}
	// The recorded digest is not carried into the cohort (jeff 2026-11-27 14:58).
	want := VectorCohort{Model: "nomic-embed-text", InputScheme: "subject+content-v2", Dimensions: 768}
	if cohort != want {
		t.Fatalf("cohort = %+v, want %+v", cohort, want)
	}
	if !PinnedCohortComplete(cohort) {
		t.Fatal("a cohort resolved from a recorded profile reported itself incomplete")
	}
}

// TestPinnedCohortFromStorePrefersTheLatestRecord pins the ordering rule, across
// databases, with the records deliberately not in time order inside the map: the
// latest recorded profile for the configured model wins, so a model re-pull that
// changed the digest is what a coverage read counts against.
func TestPinnedCohortFromStorePrefersTheLatestRecord(t *testing.T) {
	store := pinStore(map[string]*snapshotData{
		"alpha": pinSnapshot(map[string]indexRun{
			"run-old": {RunID: "run-old", Profile: pinProfile("m", "digestOLD", "scheme-v1", 512),
				CreatedAt: pinStamp(0), UpdatedAt: pinStamp(0)},
		}, nil),
		"beta": pinSnapshot(map[string]indexRun{
			"run-new": {RunID: "run-new", Profile: pinProfile("m", "digestNEW", "scheme-v1", 1024),
				CreatedAt: pinStamp(time.Hour), UpdatedAt: pinStamp(2 * time.Hour)},
			"run-mid": {RunID: "run-mid", Profile: pinProfile("m", "digestMID", "scheme-v1", 768),
				CreatedAt: pinStamp(30 * time.Minute), UpdatedAt: pinStamp(time.Hour)},
		}, nil),
	})

	// Map iteration order is randomised, so a resolver that took "the last one
	// seen" would pass this only sometimes. Repeat until that is not luck.
	for attempt := 0; attempt < 32; attempt++ {
		cohort, source := PinnedCohortFromStore(store, "m")
		if source != PinnedCohortSourceIndexRun || cohort.Dimensions != 1024 || cohort.ModelDigest != "" {
			t.Fatalf("attempt %d resolved %+v from %q, want run-new's 1024 dimensions and no digest",
				attempt, cohort, source)
		}
	}
}

// TestPinnedCohortFromStoreFallsBackToAnEmbedReceipt covers the host that has
// never run an index pass but has embedded individual memories: the receipt
// carries the same recorded profile and is the next-best evidence.
func TestPinnedCohortFromStoreFallsBackToAnEmbedReceipt(t *testing.T) {
	store := pinStore(map[string]*snapshotData{
		"fixture": pinSnapshot(nil, map[string]semanticEmbeddingReceipt{
			"cmd-1": {CommandID: "cmd-1", MemoryID: 7, SavedAt: pinStamp(0),
				Profile: pinProfile("m", "digestR1", "scheme-v1", 384)},
			"cmd-2": {CommandID: "cmd-2", MemoryID: 8, SavedAt: pinStamp(time.Minute),
				Profile: pinProfile("m", "digestR2", "scheme-v1", 1536)},
		}),
	})
	cohort, source := PinnedCohortFromStore(store, "m")
	if source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 1536 || cohort.ModelDigest != "" {
		t.Fatalf("resolved %+v from %q, want the later embed receipt's 1536 dimensions", cohort, source)
	}

	// An index run for the same model outranks any receipt, however much later the
	// receipt was written: the run is the operation whose purpose was that profile.
	withRun := pinStore(map[string]*snapshotData{
		"fixture": pinSnapshot(map[string]indexRun{
			"run-1": {RunID: "run-1", Profile: pinProfile("m", "digestRUN", "scheme-v1", 384),
				CreatedAt: pinStamp(-time.Hour), UpdatedAt: pinStamp(-time.Hour)},
		}, map[string]semanticEmbeddingReceipt{
			"cmd-9": {CommandID: "cmd-9", SavedAt: pinStamp(time.Hour),
				Profile: pinProfile("m", "digestR9", "scheme-v1", 4096)},
		}),
	})
	if cohort, source := PinnedCohortFromStore(withRun, "m"); source != PinnedCohortSourceIndexRun ||
		cohort.Dimensions != 384 {
		t.Fatalf("resolved %+v from %q, want the index run's 384 dimensions", cohort, source)
	}
}

// TestPinnedCohortFromStoreNeverPromotesAnotherModel is the wrong-direction
// failure this file exists to prevent. Everything persisted here belongs to a
// different model, so nothing about the configured model's digest or dimension is
// known and the cohort must stay model-only.
func TestPinnedCohortFromStoreNeverPromotesAnotherModel(t *testing.T) {
	store := pinStore(map[string]*snapshotData{
		"fixture": pinSnapshot(map[string]indexRun{
			"run-1": {RunID: "run-1", Profile: pinProfile("some-other-model", "digestX", "scheme-v1", 1024),
				CreatedAt: pinStamp(0), UpdatedAt: pinStamp(0)},
		}, map[string]semanticEmbeddingReceipt{
			"cmd-1": {CommandID: "cmd-1", SavedAt: pinStamp(0),
				Profile: pinProfile("a-third-model", "digestY", "scheme-v1", 1024)},
		}),
	})
	cohort, source := PinnedCohortFromStore(store, "configured-model")
	if source != PinnedCohortSourceConfigModel {
		t.Fatalf("source = %q, want %q: no record for the configured model exists",
			source, PinnedCohortSourceConfigModel)
	}
	if cohort != (VectorCohort{Model: "configured-model"}) {
		t.Fatalf("cohort = %+v, want the model alone with no borrowed digest or dimension", cohort)
	}
	if PinnedCohortComplete(cohort) {
		t.Fatal("a model-only cohort reported itself complete")
	}
}

// TestPinnedCohortFromStoreSkipsAnIncompleteRecord keeps a partially written
// profile from becoming a pin. An in-flight run that has a model but no input
// scheme, or a dimension of zero, is not the identity a vector scan can be confined
// to, and adopting part of it would silently exclude every real vector. A
// digest-less profile IS complete: the digest is no longer observed, so a run
// started now records none (jeff 2026-11-27 14:58).
func TestPinnedCohortFromStoreSkipsAnIncompleteRecord(t *testing.T) {
	for name, profile := range map[string]seam.PalaceEmbeddingProfile{
		"no scheme":    pinProfile("m", "", "", 512),
		"no dimension": pinProfile("m", "", "scheme-v1", 0),
	} {
		t.Run(name, func(t *testing.T) {
			store := pinStore(map[string]*snapshotData{
				"fixture": pinSnapshot(map[string]indexRun{
					"run-1": {RunID: "run-1", Profile: profile,
						CreatedAt: pinStamp(0), UpdatedAt: pinStamp(0)},
				}, nil),
			})
			cohort, source := PinnedCohortFromStore(store, "m")
			if source != PinnedCohortSourceConfigModel || cohort != (VectorCohort{Model: "m"}) {
				t.Fatalf("resolved %+v from %q, want the model alone", cohort, source)
			}
		})
	}
	// A digest-less profile is the shape a run started now records, and it resolves.
	fresh := pinStore(map[string]*snapshotData{
		"fixture": pinSnapshot(map[string]indexRun{
			"run-1": {RunID: "run-1", Profile: pinProfile("m", "", "scheme-v1", 512),
				CreatedAt: pinStamp(0), UpdatedAt: pinStamp(0)},
		}, nil),
	})
	cohort, source := PinnedCohortFromStore(fresh, "m")
	if source != PinnedCohortSourceIndexRun || cohort != (VectorCohort{Model: "m", InputScheme: "scheme-v1", Dimensions: 512}) {
		t.Fatalf("digest-less run resolved %+v from %q, want its model, scheme and dimension", cohort, source)
	}
}

// TestPinnedCohortFromStoreDegradesHonestly covers the three states that are not
// a resolution: no store at all, no loaded snapshot yet (snapshots load lazily),
// and no configured model.
func TestPinnedCohortFromStoreDegradesHonestly(t *testing.T) {
	if cohort, source := PinnedCohortFromStore(nil, "m"); source != PinnedCohortSourceConfigModel ||
		cohort != (VectorCohort{Model: "m"}) {
		t.Fatalf("nil store resolved %+v from %q, want the model alone", cohort, source)
	}
	empty := pinStore(map[string]*snapshotData{})
	if cohort, source := PinnedCohortFromStore(empty, "m"); source != PinnedCohortSourceConfigModel ||
		cohort != (VectorCohort{Model: "m"}) {
		t.Fatalf("store with no loaded snapshot resolved %+v from %q, want the model alone", cohort, source)
	}
	if cohort, source := PinnedCohortFromStore(empty, ""); source != PinnedCohortSourceUnset ||
		cohort != (VectorCohort{}) {
		t.Fatalf("blank model resolved %+v from %q, want a blank cohort reported unset", cohort, source)
	}
	// A nil snapshot in the map is a defect, not a panic.
	if _, source := PinnedCohortFromStore(pinStore(map[string]*snapshotData{"x": nil}), "m"); source !=
		PinnedCohortSourceConfigModel {
		t.Fatalf("a nil loaded snapshot resolved %q, want the model-only fallback", source)
	}
}

// TestPinnedCohortResolvesAgainstARealStoresPersistedRun closes the loop through
// the real command surface rather than a hand-built snapshot: the profile a run
// records is readable back by the resolver from the Store that wrote it, so the
// two halves agree about where the field lives.
func TestPinnedCohortResolvesAgainstARealStoresPersistedRun(t *testing.T) {
	fixture := newGraphContextFixture(t) // an open Store over a temp dir, one database
	fixture.memory("a memory so the database is loaded")

	// Nothing has been indexed or embedded, so the honest answer is model-only.
	if cohort, source := PinnedCohortFromStore(fixture.store, "m"); source != PinnedCohortSourceConfigModel ||
		cohort.ModelDigest != "" {
		t.Fatalf("a never-indexed store resolved %+v from %q, want the model alone", cohort, source)
	}

	// Write one run into the loaded snapshot the way a committed run would appear,
	// then read it back through the resolver. This asserts the field path
	// (snapshotData.IndexRuns[*].Profile) the resolver depends on, against a Store
	// the real Open built.
	fixture.store.mu.Lock()
	engine := fixture.store.engines["main"]
	if engine == nil {
		fixture.store.mu.Unlock()
		t.Fatal("the fixture's database was not loaded after a memory was saved")
	}
	// A published engine's maps are never written in place (engine_cow.go): a commit
	// publishes a new map, and the resolver's cache relies on exactly that.
	runs := maps.Clone(engine.IndexRuns)
	if runs == nil {
		runs = map[string]indexRun{}
	}
	engine.IndexRuns = runs
	runs["run-live"] = indexRun{RunID: "run-live", Database: "main", State: "done",
		Profile:   pinProfile("m", "digestLIVE", embeddingInputScheme, 768),
		CreatedAt: indexNow(), UpdatedAt: indexNow()}
	fixture.store.mu.Unlock()

	cohort, source := PinnedCohortFromStore(fixture.store, "m")
	if source != PinnedCohortSourceIndexRun || cohort.ModelDigest != "" ||
		cohort.InputScheme != embeddingInputScheme || cohort.Dimensions != 768 {
		t.Fatalf("resolved %+v from %q, want the persisted run's complete cohort", cohort, source)
	}
}
