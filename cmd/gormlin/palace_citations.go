package main

// palace_citations.go — W-native; no quarry provenance. The composition root's one
// construction of the Palace citation projection and its query-only service
// (contracts/catalog/palace-citations.v1.md), shared by the windowed path
// (window_normal_palace.go) and the headless path (headless.go), the same rule
// palace_recall.go, palace_crosslink.go, palace_maintenance.go,
// palace_similarity.go and palace_backup.go follow.
//
// It closes the gap docs/claude-code-palace-2f-result-2026-09-22.md records as the
// palace-citations verdict, verbatim: "Leaf projection code real and unit-tested,
// but **entirely unwired**: no tool family, no bridge route, no composition-root
// caller of `NewCitationsService`, no manifest rows — this round never touched
// citations at all." Before this file, internal/palace's NewCitationsService had
// zero callers outside its own package: eighteen leaf files and their tests, and
// nothing in the product could reach one posting.
//
// ★ THERE IS ONE DEPENDENCY AND IT IS THE PROJECTION SEAM. NewCitationsService
// takes a ProjectionSource and a logger, nothing else. The contract's reason is its
// first sentence — "a rebuildable view of the citations a memory's own text spells
// out, derived from memory text and never persisted" — so the Store is handed over
// as the seam interface it already implements (internal/palace/projection_source.go:
// `var _ ProjectionSource = (*Store)(nil)`) and this file supplies no policy, no
// scope, no default database and no vocabulary. In particular it does NOT pass a
// default scope: "Every request names its databases explicitly, at most 16, each
// catalogued; no implicit default target and no wildcard", and a composition root
// that named one would be the automatic selection r52 forbids, installed one layer
// below where anyone would look for it.
//
// ★ WHY THE PARSER'S VOCABULARY NEEDS NO WIRING HERE EITHER. Ruling 2 splits two
// things a reader might expect this file to join: "The vocabulary — which tokens
// are database names at all — is ProjectionSource.DatabaseNames, a catalog read
// that loads no snapshot and acquires nothing... The scope — what is actually read
// — is exactly the databases the caller named in its ViewSet." Both come off the
// same ProjectionSource, so there is one dependency and not two, and neither is
// this file's to configure.
//
// ★ WHAT IS NOT WIRED, AND IS NOT A GAP. `drift` reports a desired-versus-stored
// diff with `applied` always false, and the cross-database half reports
// stored_unavailable until palace-crosslink.v1.md's stored side lands (ruling 12).
// No writer is composed here for it, because "Writing those rows is a v1.1 item
// owned by palace-authority-maintenance.v1.md, after that contract's backup receipt
// is witnessed". A composition root that supplied a writer would widen the contract
// by wiring.

import (
	"log/slog"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacecitations "github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

// palaceCitationsWiring is the citations half of one open Palace store. A zero
// value is a valid unwired state — no Palace store, therefore no citations — and
// the field is nil-safe at every consumer: the bridge route refuses
// capability-not-wired and the tool family is reported unavailable at bring-up,
// never an empty posting set.
//
// service is held as the seam INTERFACE, which is what NewCitationsService already
// returns, so a zero value can never become a non-nil interface holding a nil
// pointer at a bridge Deps literal or a tool-face family mount.
type palaceCitationsWiring struct {
	service seam.PalaceCitationsService
}

// composePalaceCitations builds the projection and its service over one open
// Palace store. A nil store yields the zero value: a host with no configured
// Palace directory is a real state, and reporting it is better than constructing a
// projection over nothing.
func composePalaceCitations(palace *palacestore.Store, log *slog.Logger) palaceCitationsWiring {
	if palace == nil {
		return palaceCitationsWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	out := palaceCitationsWiring{service: palacestore.NewCitationsService(palace, log)}
	// The receipt an operator reads to know this host can answer the four citation
	// reads, and what those answers will and will not contain, without reading source.
	// The three facts reported beside the wiring flag are the ones that decide how an
	// answer must be read: freshness is stamped (the answer names the Generation it
	// was computed from), a drift is never applied, and the quarantine field is the
	// typed `not-observed` rather than a zero that would assert a clean audit nobody
	// ran (ruling 36).
	log.Info("palace citations receipt", "module", string(seam.ModulePalaceCitations), "receipt", true,
		"stage", "citations-wiring", "citations_wired", out.service != nil,
		"projection", "citations", "tool_family", toolspalacecitations.FamilyName,
		"actions", "forward,backlinks,stats,drift",
		"memory_ref_form", "<database>:<id>", "page_bound", 100, "page_default", 50,
		"scope_bound", palacestore.ProjectionMaxViewSetDatabases,
		"freshness", "stamped", "drift_applied", false, "quarantined", "not-observed")
	return out
}

// citationsService is the palace_citations family's and the bridge route's
// dependency, or nil when no Palace store was opened. It exists for symmetry with
// the sibling accessors and for one concrete reason of its own: a future change
// that made the wiring hold a concrete type would otherwise silently start handing
// consumers a non-nil interface over a nil pointer.
func (w palaceCitationsWiring) citationsService() seam.PalaceCitationsService {
	if w.service == nil {
		return nil
	}
	return w.service
}

// registerCitationsTool mounts the palace_citations agent tool on one registry.
// The contract's Wire shape paragraph names "Tool name palace_citations has actions
// forward, backlinks, stats and drift", and the 2f verdict recorded the family's
// absence as the first of four reasons that contract stayed open.
//
// It lives here beside the one construction of the service for the same reason
// registerRecallTool lives in palace_recall.go, and it reports the same two facts
// separately: a service existing and a registration having happened. A nil registry
// registers nothing and is not a failure — the headless path has no agent registry
// and reaches the same family through toolface.FamilyDeps.Citations, which is the
// path the contract's own witness plan runs on.
func (w palaceCitationsWiring) registerCitationsTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	service := w.citationsService()
	registered := registry != nil && service != nil
	if registered {
		toolspalacecitations.Register(registry, service)
	}
	log.Info("palace citations receipt", "module", string(seam.ModulePalaceCitations), "receipt", true,
		"stage", "citations-agent-tool", "tool_family", toolspalacecitations.FamilyName,
		"registered", registered, "service_wired", service != nil, "agent_registry", registry != nil)
	return registered
}
