package main

// palace_similarity.go — W-native; no quarry provenance. The composition root's
// one construction of the Palace similarity projection and its query-only service
// (contracts/catalog/palace-similarity.v1.md), shared by the windowed path
// (window_normal_palace.go) and the headless path (headless.go), the same rule
// palace_recall.go, palace_crosslink.go and palace_maintenance.go follow.
//
// It closes the gap docs/claude-code-palace-2e-result-2026-09-22.md records under
// "Autonomous work still open": "Similarity feature owner (bridge + new
// internal/tools/palacesimilarity + composition root): build the 2 bridge routes,
// the palace_similarity tool family, wire FamilyDeps.Similarity; thread an
// IndexCoverage read into cohort_memories/cohort_archived/other_cohorts/
// unrecorded_provenance (hardcoded 0 today); wire SimilarityPolicyReader/
// SimilarityCohortReader from the config authority." Before this file,
// NewSimilarityService and NewSimilarityProjection had zero callers outside
// internal/palace: the algorithm was ported and tested and nothing could reach it.
//
// Composition only. Nothing here decides a threshold, a top-K, a margin, a cap or
// a rank. What it decides is what gets wired to what, once:
//
//   - the projection's ProjectionSource is the real Store, so similarity reads
//     published Palace snapshots through the seam and nothing else;
//   - the SimilarityCohortReader is the NETWORK-FREE persisted pin, not an
//     embedder probe (see "THE COHORT" below);
//   - the SimilarityPolicyReader reads the live configuration authority for the
//     revision every built state is stamped with (see "THE POLICY" below);
//   - the four cohort-coverage wire fields are filled from the SAME
//     IndexCoverage service the bridge query and palace_index's `coverage` action
//     answer from, so Admin cannot show two different coverage numbers for one
//     snapshot (see "THE COVERAGE FIELDS" below).
//
// ★ THE COHORT. palace-similarity.v1.md: "The cohort comes from the caller's
// pinned embedding profile (seam.PalaceEmbeddingProfile) ... the projection never
// invents one." The projection's own default for a nil reader is
// Store.captureIndexProfile, which EMBEDS A PROBE STRING against the configured
// provider — a network call on a read path. This file supplies the reader instead,
// and it is the same network-free source palace_maintenance.go pins coverage with:
// palacestore.PinnedCohortFromStore reads the profile the Store already persisted
// on its own index runs and embed receipts (internal/palace/index_coverage_pin.go),
// resolved PER REBUILD because snapshots load lazily and the configured model can
// change under the operator.
//
// When nothing is persisted for the configured model the pin is INCOMPLETE, and
// this reader REFUSES rather than scanning under it. That is deliberate and it is
// the one judgement call in this file: an incomplete cohort "could never
// legitimately match" a stored vector (index_coverage.go's own rule), so a scan
// under one would return an empty neighborhood for every source — and the contract
// is explicit that no caller may read "no similar memories" out of a projection
// that could not reach its cohort. A named refusal is the observable state; an
// empty answer would be an unobserved one.
//
// ★ THE POLICY. Ruling 38 puts Threshold/TopK/Margin/RequireReciprocal under
// `palace.similarity` in config-field-catalog.v1.json, and those four rows exist
// there. The Go field LANDED on 2026-09-22 (internal/config/palace_similarity.go,
// Config.PalaceSimilarity), so the reader below now returns the CONFIGURED
// selection at the revision it was read at, and policy_source says
// "configuration". The prerequisite the catalog rows named — that
// ensureFreshness must compare BuiltUnder.ConfigRevision before a live policy
// edit is safe — landed in the same round
// (internal/palace/similarity_service.go), so an edit discards the built state
// and rebuilds instead of serving it as fresh.
//
// With NO authority (a boot path that has none) the reader falls back to the
// contract default at the boot revision and says so in policy_source, because a
// host that cannot read the authority has no configured selection to report and
// must not claim one.
//
// ★ THE COVERAGE FIELDS are palace_similarity_coverage.go's, a named split of this
// file at the decorator boundary for CLAUDE.md's 300-line bound. What this file
// decides about them is one line of composition: the wrapper is installed ONLY when
// a coverage service exists, and the receipt reports coverage_wired either way, so
// with no coverage projection the seam's documented "zero-valued ... never
// fabricated, only not yet wired" meaning stays intact instead of quietly becoming a
// different claim.

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacesimilarity "github.com/jeffpierce/gormlin/internal/tools/palacesimilarity"
)

// palaceSimilarityWiring is the similarity half of one open Palace store. A zero
// value is a valid unwired state — no Palace store, therefore no similarity — and
// every field is nil-safe at its consumer: the bridge route refuses
// capability-not-wired and the tool family is reported unavailable at bring-up.
//
// service is held as the seam INTERFACE rather than the concrete *SimilarityService
// so a zero value can never become a non-nil interface holding a nil pointer at a
// bridge Deps literal or a tool-face family mount. coverageWired records whether
// the four cohort-coverage fields are being filled, as an observation of what this
// call wired and not as a configuration flag.
type palaceSimilarityWiring struct {
	service       seam.PalaceSimilarityService
	projection    *palacestore.SimilarityProjection
	coverageWired bool
}

// composePalaceSimilarity builds the projection and its service over one open
// Palace store. coverage is palace_maintenance.go's index-coverage service and may
// be nil; authority is the one configuration authority both boot paths hold and may
// be nil, in which case the policy revision stays 0 and the cohort falls back to
// the model this call was handed.
//
// A nil store yields the zero value: a host with no configured Palace directory is
// a real state, and reporting it is better than constructing services over nothing.
func composePalaceSimilarity(palace *palacestore.Store, coverage seam.PalaceIndexCoverageService,
	authority *config.Authority, model string, configRevision uint64, log *slog.Logger) palaceSimilarityWiring {
	if palace == nil {
		return palaceSimilarityWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	policyReader := similarityPolicyReader(authority, configRevision, log)
	projection := palacestore.NewSimilarityProjection(palace, policyReader,
		similarityCohortReader(palace, authority, model, log), log)
	var service seam.PalaceSimilarityService = palacestore.NewSimilarityService(palace, projection)
	out := palaceSimilarityWiring{projection: projection}
	if coverage != nil {
		service = &similarityCoverageReader{inner: service, coverage: coverage}
		out.coverageWired = true
	}
	out.service = service
	// The receipt an operator reads to know this host can answer a neighbors and a
	// stats read, under which pin, and whether the coverage fields are real — without
	// reading source. pinned_cohort_complete is the fact that decides whether a
	// rebuild can run at all (see "THE COHORT" in the file header), so it is reported
	// beside its source rather than left to be inferred from a refusal.
	cohort, cohortSource := pinnedCohort(palace, model)
	// The POLICY ON THE RECEIPT is read through the same reader the projection will
	// use, not through DefaultSimilarityPolicy: since the field landed, a receipt
	// naming the defaults on a host whose configuration says otherwise would be a
	// receipt about a policy nothing uses. policyRevision is what that read
	// observed, which is why it is reported beside config_revision (the boot
	// revision) rather than in place of it — an operator can see whether the two
	// already differ.
	policy, policyRevision, policyErr := policyReader(context.Background())
	log.Info("palace similarity receipt", "module", string(seam.ModulePalaceSimilarity), "receipt", true,
		"stage", "similarity-wiring", "similarity_wired", out.service != nil,
		"projection", projection.ProjectionName(), "coverage_wired", out.coverageWired,
		"policy_source", similarityPolicySource(authority), "policy_read", policyErr == nil,
		"policy_revision", policyRevision,
		"threshold", policy.Threshold, "top_k", policy.TopK, "margin", policy.Margin,
		"require_reciprocal", policy.RequireReciprocal, "config_revision", configRevision,
		"pinned_model", cohort.Model, "pinned_dimensions", cohort.Dimensions,
		"pinned_cohort_complete", palacestore.PinnedCohortComplete(cohort),
		"pinned_cohort_source", cohortSource)
	return out
}

// similarityPolicySource names where the policy VALUES came from, so the receipt
// never implies a configured selection this host cannot read. With an authority it
// is "configuration": the four knobs are Config.PalaceSimilarity, read live.
// Without one there is nothing configured to read and the receipt says the values
// are the contract default at the boot revision.
func similarityPolicySource(authority *config.Authority) string {
	if authority == nil {
		return "contract-default-at-boot-revision"
	}
	return "configuration"
}

// similarityPolicyReader is the SimilarityPolicyReader the projection reads at
// rebuild start: the live `palace.similarity` selection and the exact revision it
// was read at, which together are BuiltUnder's ConfigRevision half (ruling 4).
//
// A FAILED authority read is returned as an error. The projection treats a failed
// read as no change, so a built state keeps being served, and a rebuild refuses by
// name (similarity_freshness.go, similarity_projection_rebuild.go). Substituting
// the default here would discard a state built under the configured policy and
// stamp the next rebuild with a revision whose configured policy may differ.
func similarityPolicyReader(authority *config.Authority, bootRevision uint64, log *slog.Logger) palacestore.SimilarityPolicyReader {
	watch := newSimilarityReadWatch(log, "policy")
	return func(ctx context.Context) (palacestore.SimilarityPolicy, uint64, error) {
		if authority == nil {
			return palacestore.DefaultSimilarityPolicy(), bootRevision, nil
		}
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return palacestore.SimilarityPolicy{}, 0, watch.failed(ctx, err)
		}
		watch.succeeded()
		return similarityPolicyOf(snapshot.Config.PalaceSimilarity), snapshot.Revision, nil
	}
}

// similarityPolicyOf copies the stored wire policy into the projection's own
// struct. The two are the same four knobs under two declarations — seam owns the
// wire shape a reply carries, internal/palace owns the scan policy — and neither is
// this file's to merge, so this is a field-for-field copy with no value altered
// and no default substituted: a stored zero threshold is a stored zero threshold,
// and upgrading an all-zero revision to the ruled default is the configuration
// authority's job, done once at validateSnapshot.
func similarityPolicyOf(stored seam.PalaceSimilarityPolicy) palacestore.SimilarityPolicy {
	return palacestore.SimilarityPolicy{Threshold: stored.Threshold, TopK: stored.TopK,
		Margin: stored.Margin, RequireReciprocal: stored.RequireReciprocal}
}

// similarityCohortReader is the SimilarityCohortReader the projection resolves its
// scan cohort with: the live configured embedding model from the one configuration
// authority, completed from what the Store already persisted, with NO network call.
// An incomplete pin refuses by name — see "THE COHORT" in the file header for why
// that is better than scanning a cohort nothing can match. A failed authority read
// is returned as an error rather than scanning under the boot model, which may no
// longer be the configured one.
func similarityCohortReader(palace *palacestore.Store, authority *config.Authority,
	bootModel string, log *slog.Logger) palacestore.SimilarityCohortReader {
	watch := newSimilarityReadWatch(log, "cohort")
	return func(ctx context.Context) (palacestore.VectorCohort, error) {
		model := bootModel
		if authority != nil {
			snapshot, err := authority.Read(ctx)
			if err != nil {
				return palacestore.VectorCohort{}, watch.failed(ctx, err)
			}
			watch.succeeded()
			model = snapshot.Config.MemoryEmbeddingModel
		}
		cohort, source := pinnedCohort(palace, model)
		if !palacestore.PinnedCohortComplete(cohort) {
			return palacestore.VectorCohort{}, seam.TypedError{
				Code:    seam.CodeRouteUnavailable,
				Message: "The Palace similarity cohort is not resolved: no completed index run or embed receipt records the configured embedding model's digest and dimension on this host, so no stored vector could match it.",
				UnderlyingCause: seam.UnderlyingCause{Source: string(seam.ModulePalaceSimilarity),
					Type: palacestore.CauseProjectionUnavailable, Message: "pinned cohort source " + source},
				CauseType: seam.RefusalDependencyUnavailable,
			}
		}
		return cohort, nil
	}
}

// registerSimilarityTool mounts the palace_similarity agent tool on one registry.
// The contract's Consumer paragraph names "The palace_similarity agent tool and the
// two bridge queries" as the consumers, and the 2e verdict recorded the family's
// absence as one of three reasons that contract stayed open.
//
// It lives here beside the one construction of the service for the same reason
// registerRecallTool lives in palace_recall.go, and it reports the same two facts
// separately: a service existing and a registration having happened. A nil registry
// registers nothing and is not a failure — the headless path has no agent registry
// and reaches the same family through toolface.FamilyDeps.Similarity.
func (w palaceSimilarityWiring) registerSimilarityTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	registered := registry != nil && w.service != nil
	if registered {
		toolspalacesimilarity.Register(registry, w.service)
	}
	log.Info("palace similarity receipt", "module", string(seam.ModulePalaceSimilarity), "receipt", true,
		"stage", "similarity-agent-tool", "tool_family", toolspalacesimilarity.FamilyName,
		"registered", registered, "service_wired", w.service != nil, "agent_registry", registry != nil)
	return registered
}
