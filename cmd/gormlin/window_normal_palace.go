package main

// window_normal_palace.go — W-native; no quarry provenance. A NAMED SPLIT of
// window_normal.go at the Palace boundary, for CLAUDE.md's 300-line bound:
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
//     and steps 2 and 3 must share that ONE instance (ruling 33: two projections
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
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalace "github.com/jeffpierce/gormlin/internal/tools/palace"
	toolspalaceindex "github.com/jeffpierce/gormlin/internal/tools/palaceindex"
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
	// registers palace_crosslink and palace_graph; headless.go calls the same helper.
	out.surfaces = composePalaceSurfaces(registry, palace, d.cfg.MemoryDefaultDatabase, log)
	// palace_recall, below its service so both actions are callable (palace_recall.go).
	out.surfaces.recall.registerRecallTool(registry, log)
	// maintenance and coverage share recall's AuthorityProjection; palace_maintenance.go says why.
	out.maintenance = composePalaceMaintenance(palace, out.surfaces.recall.Authority,
		d.cfg.MemoryEmbeddingModel, d.rev.Revision, configEmbeddingPin(d.configAuthority), log)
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
	if err := toolspalace.Register(registry); err != nil {
		log.Error("Palace in-app family unavailable", "module", "tools", "cause", err)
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
// TWO NIL-SAFETY CHANGES came with the move and are the only behaviour that is not a
// transcription. PalaceRecall now takes recallService() rather than the concrete
// *palacestore.RecallService field, and PalaceSimilarity/PalaceBackup take their own
// accessors, for the reason palace_recall.go states at that method: a concrete nil
// pointer assigned into an interface field is a NON-NIL interface, so the route's own
// `deps.X == nil` check would pass and the first call would panic instead of the route
// refusing capability-not-wired. On the windowed path the store is never nil (Open
// errors out above), so this changes no observed behaviour today and removes the trap.
func (p palaceComposition) applyDeps(deps *bridge.Deps, palace *palacestore.Store,
	index *palacestore.IndexService) {
	if deps == nil {
		return
	}
	deps.Palace = palace
	deps.PalaceDatabaseCreator = palace
	deps.PalaceMemory, deps.PalaceSemantic, deps.PalaceInstructions = palace, palace, palace
	deps.PalaceGraph, deps.PalaceGraphMutation = palace, palace
	deps.PalaceIndex = index
	deps.PalaceRecall = p.surfaces.recall.recallService()
	deps.PalaceIndexCoverage = p.maintenance.coverage
	deps.PalaceMaintenance = p.maintenance.maintenance
	// The five crosslink/graph verbs; router.go says why three separate fields.
	deps.PalaceGraphContext = p.surfaces.graphContext
	deps.PalaceCrosslink = p.surfaces.crosslink
	deps.PalaceCrosslinkMutation = p.surfaces.crosslinkOut
	// The two similarity queries and the three backup verbs.
	deps.PalaceSimilarity = p.similarity.service
	deps.PalaceBackup = p.backup.backupService()
	// The citations query (all four actions) and the bootstrap query. Both go through
	// their accessor for the same typed-nil reason named above.
	deps.PalaceCitations = p.citations.citationsService()
	deps.PalaceBootstrap = p.bootstrap.bootstrapService()
	// The bridge reaches the Store with no tool context, so every write
	// dependency stamps its own route kind (palace_route_writer.go): Memory
	// Bank / Admin = memory-bank-gui, repair = maintenance-repair.
	stampRouteWriters(deps)
}

// logPalaceWiringReceipt is the receipt an operator reads to know which Palace bridge
// verbs this host can actually reach, without reading source. It READS the Deps it
// reports on — deps is nil on a path that built no bridge — so every flag is an
// observation and never a promise, which is the rule logPalaceCrosslinkReceipt already
// follows for the crosslink and graph verbs.
//
// It reports the four surfaces the similarity/backup and citations/bootstrap steps
// added and defers to logPalaceCrosslinkReceipt for the five it does not own, so
// there is one line per contract group rather than one growing line for all of them.
//
// The *_wired and *_routes_mounted pairs are deliberately both reported for each
// surface: the first says this host BUILT the service, the second says its bridge
// route can actually reach it. On a headless boot the first is true and the second
// is false, and collapsing them would make a witness reading this line believe a
// route was reachable that was never constructed.
func logPalaceWiringReceipt(out palaceComposition, deps *bridge.Deps, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	logPalaceCrosslinkReceipt(out.surfaces, deps, log)
	log.Info("palace wiring receipt", "module", "cli", "receipt", true, "stage", "palace-bridge-routes",
		"similarity_wired", out.similarity.service != nil,
		"similarity_coverage_wired", out.similarity.coverageWired,
		"backup_wired", out.backup.backupService() != nil,
		"citations_wired", out.citations.citationsService() != nil,
		"bootstrap_wired", out.bootstrap.bootstrapService() != nil,
		"bootstrap_profiles_wired", out.bootstrap.profilesWired,
		"similarity_routes_mounted", deps != nil && deps.PalaceSimilarity != nil,
		"backup_routes_mounted", deps != nil && deps.PalaceBackup != nil,
		"citations_routes_mounted", deps != nil && deps.PalaceCitations != nil,
		"bootstrap_routes_mounted", deps != nil && deps.PalaceBootstrap != nil,
		"bridge_present", deps != nil)
}
