package palace

// index_coverage_pin.go — Gormlin-native; nothing ported. The earlier implementation had no
// pinned cohort and no coverage projection: its staleness checks compared each
// memory against a profile obtained from a LIVE embedder probe
// (its embedder's /api/tags call, reached through its maintenance code),
// which is exactly what this contract forbids a coverage
// read from doing. Nothing is carried from it.
//
// ★ WHAT THIS CLOSES. A cohort's identity is model, input scheme and dimension,
// while the configuration authority knows exactly one of them: MemoryEmbeddingModel
// (internal/config/config.go declares URL, model, keep-alive and timeout, and no
// scheme or dimension). So cmd/gormlin/palace_maintenance.go could only
// pin the model and had to report `pinned_cohort_complete=false` forever: there was no
// network-free source for the pinned cohort, so one replaces
// cmd/gormlin/palace_maintenance.go's pinnedCohort().
//
// ★ THE SOURCE IS ALREADY PERSISTED, AND IT IS AN OBSERVATION, NOT A GUESS. Every
// index run and every embed the Store has ever committed records the profile the
// embedder actually reported at the time, in the snapshot: snapshotData.IndexRuns
// carries indexRun.Profile and snapshotData.EmbeddingReceipts carries
// semanticEmbeddingReceipt.Profile, both seam.PalaceEmbeddingProfile, both holding
// the model, scheme and dimension the embedder reported and both preserved by every
// clone and compatibility path. A completed index run under the configured model IS
// the dimension that model produced on this host. Reading it costs one map walk over already
// loaded snapshots and NO network call, which is what "this contract counts and
// never acts" requires.
//
// ★ WHAT IS DELIBERATELY NOT DONE. A profile recorded under a DIFFERENT model is
// never promoted: it is not evidence about the configured model's dimension, and
// pinning it would make every vector in the real cohort count as an
// `other cohort` while vectors in a superseded one counted as `embedded` — the
// precise failure the projection's incomplete-pin behaviour exists to avoid. The
// stored vectors' own cohorts (View.VectorCohorts) are likewise NOT used to
// complete a pin: two cohorts of one model is what a model upgrade looks like, and
// choosing between them would be this file inventing the pin rather than reading
// one. When nothing is recorded for the configured model the cohort stays
// model-only and incomplete, exactly as before, and the caller's receipt says so.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The provenance a resolved pin carries, so a receipt reports WHERE the cohort
// came from rather than only whether it is complete.
const (
	// PinnedCohortSourceIndexRun is a completed-or-in-flight index run's recorded
	// profile: the strongest evidence, because an index run is the operation whose
	// whole purpose was to embed under that profile.
	PinnedCohortSourceIndexRun = "index_run"
	// PinnedCohortSourceEmbedReceipt is a single memory's embed receipt, used when
	// no index run under the configured model exists — an individually embedded
	// memory still records the profile the embedder reported.
	PinnedCohortSourceEmbedReceipt = "embed_receipt"
	// PinnedCohortSourceConfigModel is the model name alone: nothing is persisted
	// for this model yet, so the cohort is incomplete and the projection's
	// documented incomplete-pin behaviour applies (no vector counts as embedded).
	PinnedCohortSourceConfigModel = "config_model_only"
	// PinnedCohortSourceUnset is a blank configured model: not even the model is
	// known, and a blank cohort is reported as such rather than as a pin.
	PinnedCohortSourceUnset = "unset"
)

// cohortComplete is the one definition of "this cohort can match a stored
// vector": model, scheme and dimensions present. A digest is not part of the
// identity: it is readable on old vectors but no longer observed, so requiring it
// would make every cohort written from now on unmatchable (jeff 2026-11-27 14:58).
func cohortComplete(cohort VectorCohort) bool {
	return cohort.Model != "" && cohort.InputScheme != "" && cohort.Dimensions >= 1
}

// PinnedCohortComplete is that same predicate for a caller outside this package —
// the composition root's receipt reports it, and reporting it from a second
// hand-written condition is how two answers to one question start.
func PinnedCohortComplete(cohort VectorCohort) bool { return cohortComplete(cohort) }

// sameVectorCohort reports whether a stored vector belongs to cohort. Model,
// input scheme and dimensions are the identity; a stored digest is carried in
// VectorCohort so old data stays readable, but it is never compared (jeff
// 2026-11-27 14:58).
func sameVectorCohort(stored, cohort VectorCohort) bool {
	return sameEmbeddingModel(stored.Model, cohort.Model) && stored.InputScheme == cohort.InputScheme &&
		stored.Dimensions == cohort.Dimensions
}

// cohortFromProfile converts a recorded embedding profile to the cohort a vector
// scan is confined to. The model is its canonical spelling, as storedVectorCohort
// gives it, so a pin read from a run recorded as "m" and one recorded as
// "m:latest" are one cohort and an alias-only edit retires no similarity state.
// ConfigRevision is not part of a cohort (it travels in BuiltUnder beside it).
func cohortFromProfile(profile seam.PalaceEmbeddingProfile) VectorCohort {
	return VectorCohort{Model: canonicalEmbeddingModel(profile.Model), InputScheme: profile.InputScheme, Dimensions: profile.Dimensions}
}

// pinnedCohortCandidate is one persisted profile under consideration, with the
// recorded time that orders it and the record key that breaks a tie.
type pinnedCohortCandidate struct {
	cohort VectorCohort
	at     time.Time
	key    string
	found  bool
}

// better reports whether other supersedes c: a later recorded time wins, and
// equal times fall back to the greater record key so the result is deterministic
// rather than dependent on Go's map order.
func (c pinnedCohortCandidate) better(other pinnedCohortCandidate) bool {
	if !other.found {
		return false
	}
	if !c.found {
		return true
	}
	if other.at.After(c.at) {
		return true
	}
	if other.at.Equal(c.at) {
		return other.key > c.key
	}
	return false
}

// PinnedCohortFromStore reports the complete VectorCohort to pin a coverage read
// against for the configured embedding model, read from what the Store has already
// persisted, with NO network call and no embedder probe.
//
// It returns the cohort and the source constant naming where it came from. A
// caller pins the returned cohort unconditionally: a model-only cohort is the
// honest state when nothing is recorded yet, and the projection already documents
// what an incomplete pin counts (nothing as `embedded`).
//
// Lifetime and scope, stated because they bound what this can answer: it reads the
// snapshots this Store currently holds loaded. Snapshots load lazily, so a
// database not yet opened contributes nothing and the NEXT resolve after it loads
// sees it — which is why the caller resolves per read rather than once at boot. It
// takes the Store's read lock, holds no bytes, and returns only value types.
func PinnedCohortFromStore(store *Store, model string) (VectorCohort, string) {
	if model == "" {
		return VectorCohort{}, PinnedCohortSourceUnset
	}
	fallback := VectorCohort{Model: canonicalEmbeddingModel(model)}
	if store == nil {
		return fallback, PinnedCohortSourceConfigModel
	}

	var fromRun, fromReceipt pinnedCohortCandidate
	store.mu.RLock()
	for _, engine := range store.engines {
		if engine == nil {
			continue
		}
		for runID, run := range engine.IndexRuns {
			consider(&fromRun, run.Profile, model, runID, run.UpdatedAt, run.CreatedAt)
		}
		for commandID, receipt := range engine.EmbeddingReceipts {
			consider(&fromReceipt, receipt.Profile, model, commandID, receipt.SavedAt)
		}
	}
	store.mu.RUnlock()

	if fromRun.found {
		return fromRun.cohort, PinnedCohortSourceIndexRun
	}
	if fromReceipt.found {
		return fromReceipt.cohort, PinnedCohortSourceEmbedReceipt
	}
	return fallback, PinnedCohortSourceConfigModel
}

// consider folds one persisted profile into the running best candidate. A profile
// for another model, or one that is not complete, is not a pin and is skipped
// rather than partially adopted. stamps are tried in order and the first that
// parses is the record's time; an unparseable set leaves the zero time, which can
// still win only when nothing better was recorded.
func consider(best *pinnedCohortCandidate, profile seam.PalaceEmbeddingProfile,
	model, key string, stamps ...string) {
	if !sameEmbeddingModel(profile.Model, model) {
		return
	}
	cohort := cohortFromProfile(profile)
	if !cohortComplete(cohort) {
		return
	}
	candidate := pinnedCohortCandidate{cohort: cohort, key: key, found: true}
	for _, stamp := range stamps {
		if parsed, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
			candidate.at = parsed
			break
		}
	}
	if best.better(candidate) {
		*best = candidate
	}
}
