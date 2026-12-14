package main

// window_normal_palace.go — Gormlin-native; nothing ported. A NAMED SPLIT of
// window_normal.go at the Palace boundary, for the 300-line file limit:
// composeNormal stood at 299 lines with six Palace composition lines and six Palace
// lines inside its bridge.Deps literal, and the similarity and backup wiring this
// step adds would have carried it past the bound. Nothing moved out of it but those
// two Palace blocks, and no behaviour moved with them except the two nil-safety
// changes named below.
//
// So this file is the windowed path's ONE answer to "which Palace surfaces does this
// host build, and which of them does its bridge carry". The headless path answers the
// same two questions for itself in headless.go, over the same five composePalace*
// helpers, because a headless face must not drift from a windowed one
// (toolface.go, faceComposition).
//
// ORDER IS LOAD-BEARING IN composeWindowPalace, and every step below is placed
// because something earlier produces what it needs:
//
//  1. composePalaceSurfaces first, because it builds recall's AuthorityProjection
//     and steps 2 and 3 must share that ONE instance (two projections
//     over one graph is the disagreement single ownership exists to prevent).
//  2. composePalaceMaintenance, because its index-coverage projection is what
//     palace_index's `coverage` action and step 3's cohort-coverage fields both read.
//  3. composePalaceSimilarity, because it takes that coverage service.
//  4. composePalaceBackup, which depends on nothing but the Store.
//  5. composePalaceCitations, which depends on nothing but the Store as a
//     ProjectionSource — the projection's whole dependency (palace_citations.go).
//  6. composePalaceBootstrap, which takes the Store and the configuration
//     authority, because `palace.profiles` is read per call through it
//     (palace_bootstrap.go). Neither of the last two depends on the first four, so
//     they are last rather than interleaved: the order above is a dependency chain
//     and these two are not part of it.
//
// Each family is registered on the agent registry BELOW the service it needs, for the
// reason palace_crosslink.go and palace_maintenance.go both state: a registration made
// above its service can only mount the family nil, and then the action is refused
// rather than callable.

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/bridge"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	toolspalaceindex "github.com/jeffpierce/gormlin/internal/tools/palaceindex"
	toolspalacememory "github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

// palaceComposition is every Palace surface one open store owes this host, in one
// value, so window_normal.go names Palace once and toolface.go's windowFace takes one
// parameter instead of four. A zero value is a valid unwired state throughout: every
// member is nil-safe at its consumer.
type palaceComposition struct {
	surfaces    palaceSurfaces
	maintenance palaceMaintenanceWiring
	similarity  palaceSimilarityWiring
	backup      palaceBackupWiring
	citations   palaceCitationsWiring
	bootstrap   palaceBootstrapWiring
	agentDefs   agentDefDeleteReceipts
}

// composeWindowPalace builds all four over one open Palace store and mounts every
// Palace family on registry. See the file header for why the order is what it is.
//
// It takes the window's registry, store, index service and configuration snapshot
// explicitly rather than the whole windowDeps, so the dependency it actually has on
// the window is visible: the configuration authority, the configured model, the boot
// revision and the default database name. Nothing about a window reaches Palace.
func composeWindowPalace(registry *tools.Registry, palace *palacestore.Store,
	index *palacestore.IndexService, d windowDeps, log *slog.Logger) palaceComposition {
	out := palaceComposition{}
	if registry != nil && palace != nil {
		registry.SetPalaceDatabaseCatalog(palace)
	}
	// registers palace_crosslink and palace_graph; headless.go calls the same helper.
	out.surfaces = composePalaceSurfaces(registry, palace, d.cfg.MemoryDefaultDatabase, log)
	// palace_recall, below its service so both actions are callable (palace_recall.go).
	out.surfaces.recall.registerRecallTool(registry, log)
	// palace_memory gets the same save-time occurrence check the outside tool face
	// mounts (internal/toolface/occurrence_on_save.go): a create asks recall whether
	// the new memory is another occurrence of a stored one, and the receipt says
	// linked/suggested/none. The Store is recall's projection source and both graph
	// halves, and recall is composed just above, so the check can run; where either
	// is absent OccurrenceCheckedMemory leaves the plain store, the same rule the
	// tool face applies.
	if palace != nil {
		toolspalacememory.Register(registry, toolface.OccurrenceCheckedMemory(palace,
			out.surfaces.recall.recallService(), palace, palace))
	}
	// maintenance and coverage share recall's AuthorityProjection; palace_maintenance.go says why.
	out.maintenance = composePalaceMaintenance(palace, out.surfaces.recall.Authority,
		d.cfg.MemoryEmbeddingModel, d.rev.Revision, configEmbeddingPin(d.configAuthority), log)
	out.maintenance.bindRecallCoverage(out.surfaces.recall, log)
	out.maintenance.registerMaintenanceTool(registry, log)
	// Moved below the coverage wiring so palace_index's `coverage` action is callable,
	// not refused.
	toolspalaceindex.Register(registry, index, out.maintenance.coverage)
	// Similarity takes the SAME coverage service, so its four cohort-coverage fields
	// and palace_index's `coverage` action cannot report different numbers for one
	// snapshot (palace_similarity.go, "THE COVERAGE FIELDS").
	out.similarity = composePalaceSimilarity(palace, out.maintenance.coverage,
		d.configAuthority, d.cfg.MemoryEmbeddingModel, d.rev.Revision, log)
	out.similarity.registerSimilarityTool(registry, log)
	// Backup holds the Store itself as seam.PalaceBackupService: there is no second
	// writer to construct (palace_backup.go).
	out.backup = composePalaceBackup(palace, log)
	out.backup.registerBackupTool(registry, log)
	// Citations reads the Store as a ProjectionSource and nothing else; it supplies no
	// default scope, because every request names its databases explicitly
	// (palace_citations.go).
	out.citations = composePalaceCitations(palace, log)
	out.citations.registerCitationsTool(registry, log)
	// Bootstrap takes the native Palace registry as its routing authority. The
	// configuration surface projects and edits this one registry.
	out.bootstrap = composePalaceBootstrap(palace, d.configAuthority, log)
	out.bootstrap.registerBootstrapTool(registry, log)
	out.agentDefs = agentDefDeleteReceipts{configuration: d.configAuthority, log: log}
	if err := toolspalace.Register(registry); err != nil {
		log.Error("Palace in-app family unavailable", "effect", "palace_tools_unavailable", "module", "tools", "cause", err)
	}
	return out
}

// applyDeps fills the Palace members of this host's bridge dependency set. It is a
// method rather than lines inside the Deps literal so the Palace surfaces have one
// assignment point that the composition above can be read against; every other member
// of Deps stays in that literal.
//
// palace is passed separately because the Store IS three of these authorities at once
// — the memory/semantic/instruction store, the graph query half and the graph mutation
// half — and naming it at each one is what keeps "the Store is the single owner of
// bytes" readable at this seam.
//
// PalaceRecall takes recallService() rather than the concrete *palacestore.RecallService
// field, for the reason palace_recall.go states at that method: a concrete nil pointer
// assigned into an interface field is a NON-NIL interface, so the route's own
// `deps.X == nil` check would pass and the first call would panic instead of the route
// refusing capability-not-wired. Backup has no
// bridge route; agents and the tool face reach them.
func (p palaceComposition) applyDeps(deps *bridge.Deps, palace *palacestore.Store,
	index *palacestore.IndexService) {
	if deps == nil {
		return
	}
	deps.Palace = palace
	deps.PalaceDatabaseCreator = palace
	deps.PalaceMemory, deps.PalaceSemantic = palace, palace
	deps.PalaceGraph, deps.PalaceGraphMutation = palace, palace
	deps.PalaceIndex = index
	deps.PalaceRecall = p.surfaces.recall.recallService()
	deps.PalaceCitations = p.citations.citationsService()
	deps.PalaceBootstrap = p.bootstrap.bootstrapService()
	deps.PalaceSimilarity = p.similarity.service
	// The bridge reaches the Store with no tool context, so every write
	// dependency stamps its own route kind (palace_route_writer.go): Memory
	// Bank / Admin = memory-bank-gui, repair = maintenance-repair.
	stampRouteWriters(deps)
	deps.PalaceMemory = p.agentDefs.wrap(deps.PalaceMemory) // names the agent an agent_def delete removes (agent_def_delete_receipt.go)
}
