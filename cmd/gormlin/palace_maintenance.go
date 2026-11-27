package main

// palace_maintenance.go — Gormlin-native; nothing ported. The composition root's
// one construction of the Palace maintenance service
// (the authority-maintenance contract) and the index-coverage
// projection it delegates its vector counts to
// (the index-coverage contract), shared by the windowed path
// (window_normal.go) and the headless path (headless.go), the same rule
// palace_recall.go and palace_crosslink.go follow.
//
// It closes a cross-owner wiring gap: both surfaces were built and wired
// to neither, so gormlin.palace.maintenance.audit.v1 and .repair.v1 replied
// ERR-ROUTE-UNAVAILABLE and every audit that did run would have reported
// `coverage_unavailable=index_coverage_unwired`.
//
// Composition only. Nothing here decides a count, a page bound, a gate or a
// cohort rule. What it decides is what gets wired to what, once:
//
//   - the audit and the repair are ONE service over the real Store, because the
//     contract's consumer list drives both through one seam;
//   - the AuthorityProjection is the SAME instance recall already built
//     (palace_recall.go). NewMaintenanceService would construct its own if handed
//     nil, and then the audit's fork heads and the recall stage's exclusions would
//     be two projections over one graph — exactly the disagreement single
//     ownership exists to prevent;
//   - the IndexCoverage projection is handed to the audit rather than the audit
//     counting vectors itself, and the SAME instance answers the bridge query and
//     the palace_index `coverage` action, so the four readers the coverage
//     contract names cannot report different numbers for one snapshot.
//
// THE PINNED COHORT IS RESOLVED FROM PERSISTED STATE, AND ITS SOURCE IS REPORTED.
// A cohort's identity is model, input scheme and dimension (the index-coverage
// contract's Identity); a stored model digest is still readable on old vectors but
// is never required or compared. Configuration knows only the model name: the
// dimension is what the embedding provider reports on a real embed call (no digest
// is observed at all, jeff 2026-11-27 14:58), and a coverage read may not make a network
// call — "this contract counts and never acts", "no re-embed". This file therefore
// pinned the model alone and reported `pinned_cohort_complete=false` forever.
//
// It no longer has to. The Store already persisted that provider report, on every
// index run and every embed it committed, and internal/palace/index_coverage_pin.go
// reads it back with no network call — see that file's header for the evidence and
// for what it deliberately refuses to infer. pinnedCohort below is that read, and
// it is resolved PER COVERAGE READ rather than once at boot, because snapshots load
// lazily and the configured model can change under the operator.
//
// When nothing is persisted for the configured model the cohort is still model-only
// and the projection's documented incomplete-pin behaviour applies unchanged: every
// stored vector falls to an other cohort or to legacy_unrecorded and NONE silently to
// `embedded`, because an incomplete cohort could never legitimately match one
// (index_coverage.go, computeIndexCoverage). Both receipts below report
// `pinned_cohort_complete` and `pinned_cohort_source`, so an operator reads whether
// `embedded` counts against a fully resolved pin and where that pin came from,
// rather than inferring either from a zero.

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacemaintenance "github.com/jeffpierce/gormlin/internal/tools/palacemaintenance"
)

// palaceMaintenanceWiring is the maintenance and coverage half of one open Palace
// store. A zero value is a valid unwired state — no Palace store, therefore no
// audit and no coverage — and both fields are nil-safe at every consumer: the
// bridge routes refuse with ERR-ROUTE-UNAVAILABLE and the palace_index `coverage`
// action reports its own unavailability.
//
// Both fields are held as the seam INTERFACE rather than the concrete projection,
// so a zero value can never become a non-nil interface holding a nil pointer at a
// bridge Deps literal or a tool-face family mount.
type palaceMaintenanceWiring struct {
	maintenance seam.PalaceMaintenanceService
	coverage    seam.PalaceIndexCoverageService
}

// palaceEmbeddingPin reads the configuration the coverage counts are relative to,
// cheaply and with no network call: the configured embedding model and the
// configuration revision it was read at. A failed read retains its cause.
type palaceEmbeddingPin func(ctx context.Context) (model string, configRevision uint64, err error)

// configEmbeddingPin is that read against the one configuration authority both
// boot paths already hold — the same authority Admin, the AI surface and a
// watched-file edit write through, so a coverage read is pinned to the live
// selection and not to a launch-time copy of it. A nil authority yields a nil pin
// and the boot pin then stands, which is stated rather than silently assumed.
func configEmbeddingPin(authority *config.Authority) palaceEmbeddingPin {
	if authority == nil {
		return nil
	}
	return func(ctx context.Context) (string, uint64, error) {
		snapshot, err := authority.Read(ctx)
		if err != nil {
			return "", 0, err
		}
		return snapshot.Config.MemoryEmbeddingModel, snapshot.Revision, nil
	}
}

// composePalaceMaintenance builds both surfaces over one open Palace store.
// authority is recall's AuthorityProjection and must be the same instance; pin is
// the live configuration read described in the file header and may be nil, in
// which case the boot pin stands for the process's lifetime.
//
// A nil store yields the zero value: a host with no configured Palace directory is
// a real state, and reporting it is better than constructing services over
// nothing.
func composePalaceMaintenance(palace *palacestore.Store, authority *palacestore.AuthorityProjection,
	model string, configRevision uint64, pin palaceEmbeddingPin, log *slog.Logger) palaceMaintenanceWiring {
	if palace == nil {
		return palaceMaintenanceWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	projection := palacestore.NewIndexCoverage(log)
	cohort, cohortSource := pinnedCohort(palace, model)
	projection.SetPinnedCohort(cohort, configRevision)
	reader := &indexCoverageReader{projection: projection, store: palace, pin: pin, log: log,
		lastCohort: cohort, lastSource: cohortSource, lastRevision: configRevision}
	maintenance := palacestore.NewMaintenanceService(palace, authority, projection, log)
	maintenance.SetCoveragePin(reader.maintenanceCoveragePin)
	out := palaceMaintenanceWiring{maintenance: maintenance, coverage: reader}
	// The receipt an operator reads to know this host can answer an audit, a
	// repair and a coverage read — and under which pin — without reading source.
	log.Info("palace maintenance receipt", "module", string(seam.ModulePalaceIndexCoverage), "receipt", true,
		"stage", "maintenance-wiring", "maintenance_wired", out.maintenance != nil,
		"coverage_wired", out.coverage != nil, "authority_shared_with_recall", authority != nil,
		"projection", projection.ProjectionName(), "pinned_model", cohort.Model,
		// Both facts, both observed: whether the cohort is complete enough to match
		// a stored vector at all, and WHERE its three non-configuration fields came
		// from. A boot-time resolve sees only the snapshots already loaded, so
		// config_model_only here is a normal state that a later read can improve —
		// which is why the reader below re-resolves rather than trusting this one.
		"pinned_cohort_complete", palacestore.PinnedCohortComplete(cohort),
		"pinned_cohort_source", cohortSource,
		"pinned_dimensions", cohort.Dimensions,
		"pinned_config_revision", configRevision, "live_pin_wired", pin != nil)
	return out
}

// registerMaintenanceTool mounts the palace_maintenance agent tool on one
// registry. The contract's Consumers list names "the palace_maintenance tool with
// the same authority", and
// its absence was the remaining gap: audit could not be exercised headlessly (no
// palace_maintenance family). The wiring itself was already verified genuine;
// this is the missing consumer, not a second service.
//
// It lives here beside the one construction of that service for the same reason
// registerRecallTool lives in palace_recall.go, and it reports the same two facts
// separately: a service existing and a registration having happened. A nil
// registry registers nothing and is not a failure — the headless path has no agent
// registry and reaches the same family through toolface.FamilyDeps.Maintenance.
func (w palaceMaintenanceWiring) registerMaintenanceTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	registered := registry != nil && w.maintenance != nil
	if registered {
		toolspalacemaintenance.Register(registry, w.maintenance)
	}
	log.Info("palace maintenance receipt", "module", string(seam.ModulePalaceIndexCoverage), "receipt", true,
		"stage", "maintenance-agent-tool", "tool_family", toolspalacemaintenance.FamilyName,
		"registered", registered, "service_wired", w.maintenance != nil, "agent_registry", registry != nil)
	return registered
}

// pinnedCohort resolves the cohort a coverage read is counted against from the
// configured model plus what the Store ALREADY PERSISTED about that model, with no
// network call and no embedder probe: internal/palace/index_coverage_pin.go reads
// the seam.PalaceEmbeddingProfile recorded on the Store's own index runs and embed
// receipts, which carries the input scheme and dimension that model actually
// reported on this host.
//
// It returns the cohort and the source it came from, so the receipt reports
// provenance rather than only completeness. A nil store or a model with nothing
// recorded yields the model-only cohort this function used to return
// unconditionally, and the projection's documented incomplete-pin behaviour then
// applies (no stored vector counts as `embedded`, none silently). Nothing is
// guessed: a profile recorded under a different model is never promoted. See that
// file's header for why the stored vectors' own cohorts are not used either.
func pinnedCohort(palace *palacestore.Store, model string) (palacestore.VectorCohort, string) {
	return palacestore.PinnedCohortFromStore(palace, model)
}

// indexCoverageReader is the composition-root adapter from the projection's
// Read(ctx, source, query) to the one-argument seam service the bridge route and
// the tool action consume. It exists here, and not in internal/palace, because the
// projection's source is a composition decision: this adapter is the only place
// that says "the source is the real Store". It holds the *Store, never a View, a
// ViewSet or a Generation, so no snapshot outlives a call at this boundary.
type indexCoverageReader struct {
	projection *palacestore.IndexCoverage
	store      *palacestore.Store
	pin        palaceEmbeddingPin
	log        *slog.Logger

	// mu guards the last pin this reader applied, so a pin CHANGE gets exactly one
	// receipt line however many concurrent reads observe it. It guards nothing the
	// projection owns: SetPinnedCohort takes the projection's own lock.
	mu           sync.Mutex
	lastCohort   palacestore.VectorCohort
	lastSource   string
	lastRevision uint64
	pinFailure   string
	// pinResolve serializes network-free cohort resolution and publication, so
	// two reads at the same configuration revision cannot publish out of order.
	pinResolveOnce sync.Once
	pinResolve     chan struct{}
}

var _ seam.PalaceIndexCoverageService = (*indexCoverageReader)(nil)

// ReadIndexCoverage re-pins from live configuration before reading, so an operator
// who changes the embedding model through Admin, the AI surface or a watched-file
// edit sees the next `freshness=current` read counted against the new model rather
// than against whatever was configured at boot. Failure refuses a current read;
// a stamped read can still return the last built state with an unverified pin.
func (r *indexCoverageReader) ReadIndexCoverage(ctx context.Context,
	query seam.PalaceIndexCoverageQuery) (seam.PalaceIndexCoverageReply, error) {
	if r.pin != nil {
		model, revision, err := r.pin(ctx)
		if err != nil {
			return r.readWithPinFailure(ctx, query, err)
		}
		// Resolved per read, not once at boot, for two reasons that both matter:
		// the configured model can change under the operator, and the Store loads
		// its snapshots lazily — so the index run that completes this cohort may
		// only become readable after some database has been opened. Both are
		// still network-free; see pinnedCohort.
		cohort, err := r.resolveCoveragePin(ctx, model, revision)
		if err != nil {
			return seam.PalaceIndexCoverageReply{}, err
		}
		r.notePinRecovery()
		reply, err := r.projection.ReadPinned(ctx, r.store, query, cohort, revision)
		if err == nil {
			if coveragePinMatches(reply, cohort, revision) {
				reply.PinStatus = "verified"
			} else {
				reply.PinStatus, reply.PinCause = "different", "built_pin_differs"
			}
		}
		return reply, err
	}
	reply, err := r.projection.Read(ctx, r.store, query)
	if err == nil {
		reply.PinStatus = "boot_only"
	}
	return reply, err
}

// notePin emits one receipt when the pin this reader applies actually CHANGES —
// a model switch, or the moment a persisted profile first completes a cohort that
// was model-only. An unchanged pin is silent, so the line marks a transition
// instead of counting reads.
func (r *indexCoverageReader) notePin(cohort palacestore.VectorCohort, source string, revision uint64) {
	r.mu.Lock()
	if revision < r.lastRevision {
		r.mu.Unlock()
		return
	}
	changed := cohort != r.lastCohort || source != r.lastSource || revision != r.lastRevision
	r.lastCohort, r.lastSource, r.lastRevision = cohort, source, revision
	r.mu.Unlock()
	if !changed {
		return
	}
	log := r.log
	if log == nil {
		log = slog.Default()
	}
	log.Info("palace maintenance receipt", "module", string(seam.ModulePalaceIndexCoverage), "receipt", true,
		"stage", "coverage-pin", "pinned_model", cohort.Model,
		"pinned_cohort_complete", palacestore.PinnedCohortComplete(cohort),
		"pinned_cohort_source", source, "pinned_dimensions", cohort.Dimensions,
		"pinned_config_revision", revision)
}
