package main

// palace_crosslink.go — W-native; no quarry provenance. The composition root's
// one construction of the Palace crosslink surfaces and the graph
// context/expansion surface, shared by the windowed path (window_normal.go) and
// the headless path (headless.go) so both own the same shape rather than two
// drifting copies — the same rule palace_recall.go follows.
//
// It is composition only. Every algorithm lives in internal/palace under
// contracts/catalog/palace-crosslink.v1.md; nothing here decides a cap, a bound,
// a page order or a class. What this file decides is what gets wired to what,
// once:
//
//   - the crosslink reader takes the real Store twice, as two separate
//     authorities: the ProjectionSource it acquires ViewSets from (the projection
//     seam, ruling 3) and the CrosslinkRowSource it reads the durable cross rows
//     and the crosslink revision from (the catalog file's additive fields,
//     rulings 21/43). They are the same object and deliberately not the same
//     parameter, so the reader cannot reach one through the other;
//   - the crosslink writer is the Store itself, which is the ONE writer of
//     crosslink bytes: "Required service composition is direct at compile time;
//     no alternate store writer and no SQLite graph mirror";
//   - the graph context/expansion service takes the Store as its
//     ProjectionSource only. It owns no bytes, retains nothing, and acquires a
//     View per call.
//
// It is also the one place the palace_graph family is mounted on an agent
// registry, which it was not when this file was written: ruling 23 gives that
// family the two read-only actions `context` and `expand`, they read the graph
// context service built here, and a registration made before this service exists
// can only mount them nil. Registering here is the same move the coverage wiring
// made for palace_index's `coverage` action — mount below the service so the
// action is callable rather than refused.
//
// The receipt is emitted by logPalaceCrosslinkReceipt, not by the constructor,
// because one of its facts is not knowable at construction time: whether this
// host's bridge actually carries the five crosslink/graph routes is a property of
// the built bridge.Deps, and the windowed path builds that after this call while
// the headless path builds none at all. The receipt therefore READS the Deps it
// reports on, so bridge_routes_mounted is an observation and never a promise.

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/bridge"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacecrosslink "github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	toolspalacegraph "github.com/jeffpierce/gormlin/internal/tools/palacegraph"
)

// palaceSurfaces is every Palace read/write surface one open store owes its
// consumers beyond the memory, semantic, graph and index families the store
// implements directly. A zero value is a valid unwired state — no Palace store,
// therefore no recall, no crosslink and no graph context — and every field is
// nil-safe at its consumer.
type palaceSurfaces struct {
	recall       palaceRecallWiring
	crosslink    seam.PalaceCrosslinkQueryService
	crosslinkOut seam.PalaceCrosslinkMutationService
	graphContext seam.PalaceGraphContextService
	// agentRegistryMounted records that composePalaceSurfaces was given a registry
	// and mounted palace_graph and palace_crosslink on it. It is an observation of
	// what this call did, not a configuration flag.
	agentRegistryMounted bool
	// graphContextMounted records that palace_graph's `context` and `expand` actions
	// reached a non-nil graph context service. On the windowed path that is the
	// registration this call made; on the headless path there is no agent registry
	// and the same instance reaches the tool face through
	// toolface.FamilyDeps.GraphContext (toolface.go, familyDeps), so one flag covers
	// both surfaces honestly.
	graphContextMounted bool
}

// composePalaceSurfaces builds them over one open Palace store and, when
// registry is non-nil, mounts the palace_crosslink family on it beside the
// palace_memory/palace_semantic/palace_index/palace_graph registrations the
// windowed path makes. registry is nil on the headless path, which has no agent
// tool registry of its own: there the tool face mounts its own per-face copy from
// toolface.FamilyDeps, because a face serves exactly the families its
// configuration names and never a whole registry.
//
// A nil store yields the zero value and registers nothing: a host with no
// configured Palace directory is a real state, and reporting it is better than
// constructing services over nothing.
func composePalaceSurfaces(registry *tools.Registry, palace *palacestore.Store, defaultDatabase string, log *slog.Logger) palaceSurfaces {
	if palace == nil {
		return palaceSurfaces{}
	}
	if log == nil {
		log = slog.Default()
	}
	out := palaceSurfaces{
		recall:    composePalaceRecall(palace, defaultDatabase, log),
		crosslink: palacestore.NewCrosslinkService(palace, palace, log),
		// The Store is the one writer. It is held as the interface rather than
		// the concrete type so a nil store can never become a non-nil interface
		// holding a nil pointer at a tool-face family mount.
		crosslinkOut: palace,
		graphContext: palacestore.NewGraphContextService(palace, log),
	}
	if registry != nil {
		toolspalacecrosslink.Register(registry, out.crosslink, out.crosslinkOut)
		// palace_graph, with its two read halves and its writer. The Store is both
		// the query and the mutation authority; the context service is the third,
		// separate one, and a nil third degrades exactly two actions.
		toolspalacegraph.Register(registry, palace, palace, out.graphContext)
		out.agentRegistryMounted = true
	}
	out.graphContextMounted = out.graphContext != nil
	return out
}

// logPalaceCrosslinkReceipt is the receipt an operator reads to know this host can
// answer a crosslink query, follow one across an explicitly named scope, edit one,
// and read or walk a graph neighborhood — without reading source.
//
// deps is the bridge dependency set this host actually built, or nil when it built
// none (the headless path has no bridge at all). bridge_routes_mounted is computed
// from it rather than asserted, because "the routes exist in the binary" and "this
// host's bridge can reach the services behind them" are different facts and only
// the second one is worth a receipt.
func logPalaceCrosslinkReceipt(out palaceSurfaces, deps *bridge.Deps, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	bridgeRoutes := deps != nil && deps.PalaceCrosslink != nil &&
		deps.PalaceCrosslinkMutation != nil && deps.PalaceGraphContext != nil
	log.Info("palace crosslink receipt", "module", string(seam.ModulePalaceCrosslink), "receipt", true,
		"stage", "crosslink-wiring", "query_wired", out.crosslink != nil,
		"mutation_wired", out.crosslinkOut != nil, "graph_context_wired", out.graphContext != nil,
		"tool_family", toolspalacecrosslink.FamilyName+","+toolspalacegraph.FamilyName,
		"agent_registry_mounted", out.agentRegistryMounted,
		"graph_context_mounted", out.graphContextMounted,
		"bridge_routes_mounted", bridgeRoutes, "bridge_present", deps != nil)
}
