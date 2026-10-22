// W-native; no quarry provenance. Reference: the quarry's
// internal/mcp/server/server.go composed a second, dynamic tool-source list
// for its face; palace-tool-face.v1.md explicitly does not carry that
// (manifest: "not carried in v1... tools-contract.v1.md owns registry
// composition in W; the face serves that registry and does not assemble a
// second set"). families.go is therefore new W-native composition, not a
// port: it is the one place that turns a face's configured family-name list
// into calls against the *existing*, already-owned family registrars
// (internal/tools/palacememory, palacegraph, palacesemantic, palaceindex,
// …), so the server owner (palace-tool-face.v1.md's opus join, listener.go
// and tools_call.go) mounts exactly the families a face names and nothing
// else.
//
// "Tool exposure is explicit and per face: a face serves exactly the
// families its configuration names, and a family it does not name is
// neither listed nor callable. There is no implicit 'every registered
// tool'." (palace-tool-face.v1.md). MountFamilies is where that rule is
// enforced: an unnamed family is never mounted, and a named family whose
// backing service this worktree does not yet have is reported, not
// silently skipped.
package toolface

// Named split for CLAUDE.md's 300-line bound: families_mounters.go holds the
// mounter table this file's KnownFamilies and MountFamilies consult, one nil
// check and one Register call per family name. This file keeps the contract —
// which service backs which family and what a nil one means — and imports no
// family leaf, because naming them is the table's job.
import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// FamilyDeps carries every backing service a mountable family needs, one
// field per family. A nil field means this worktree does not yet have that
// family's service wired (most commonly: the owning leaf has not landed
// yet); MountFamilies reports such a family as unavailable rather than
// mounting a handler that would panic on first call.
//
// Fields exist here only for families this leaf can actually mount today.
//
// palace_citations and palace_bootstrap ARE listed as of the citations/bootstrap
// wiring step, and the earlier sentence saying palace_citations "has not landed a
// seam service in this worktree" is gone because it is no longer true:
// internal/seam/palace_citations.go declares PalaceCitationsService with
// internal/palace's citation projection behind it (the composition root builds it
// in cmd/gormlin/palace_citations.go through NewCitationsService), and
// internal/seam/palace_bootstrap.go declares PalaceBootstrapService with
// internal/palace's BootstrapService behind it (built in
// cmd/gormlin/palace_bootstrap.go, over the configuration authority's
// palace.profiles as its ProfileSource). Both families mount for real, which takes
// this leaf's mountable set from nine families to ELEVEN.
//
// palace_similarity and palace_backup ARE listed as of the similarity/backup
// wiring step, and the earlier sentence naming them beside palace_citations is
// gone because it is no longer true: internal/seam/palace_similarity.go declares
// PalaceSimilarityService with internal/palace's SimilarityService behind it (the
// composition root builds it in cmd/gormlin/palace_similarity.go), and
// internal/seam/palace_backup.go declares PalaceBackupService, which
// internal/palace's Store implements directly (cmd/gormlin/palace_backup.go holds
// it as that interface). Both families mount for real, which takes this leaf's
// mountable set from seven families to NINE.
//
// palace_recall and palace_maintenance ARE listed as of this step, and the
// earlier sentence saying recall "has not landed a seam service" is gone because
// it is no longer true: internal/seam/palace_recall.go declares
// PalaceRecallService and internal/palace/recall.go implements it (the
// composition root builds it in cmd/gormlin/palace_recall.go), and
// internal/seam/palace_maintenance.go declares PalaceMaintenanceService with
// internal/palace's maintenance service behind it (built in
// cmd/gormlin/palace_maintenance.go). Both families mount for real.
//
// palace_crosslink IS listed as of the crosslink owner's query/follow step:
// internal/seam/palace_crosslink.go and palace_crosslink_query.go declare its
// two services and internal/palace implements both, so the family mounts for
// real. Its two halves are separate fields on purpose — the reader and the
// writer are separate authorities, and a face with only one of them reports the
// other unavailable on the action that needs it rather than failing the family.
type FamilyDeps struct {
	Memory        seam.PalaceMemoryService
	GraphQuery    seam.PalaceGraphService
	GraphMutation seam.PalaceGraphMutationService
	// GraphContext backs palace_graph's two read-only actions `context` and
	// `expand` alone (prime's Palace seam ruling 23;
	// contracts/catalog/palace-crosslink.v1.md "Query, follow and face"). It is a
	// SEPARATE field from GraphQuery/GraphMutation because it is a separate
	// authority: the query and mutation halves are the Store itself, and this is a
	// read-only projection consumer that owns no bytes. A nil here mounts
	// palace_graph with query, link and unlink and refuses the two new actions with
	// a typed cause, rather than withdrawing the family — see the palacegraph
	// mounter below.
	GraphContext      seam.PalaceGraphContextService
	Semantic          seam.PalaceSemanticService
	Index             seam.PalaceIndexService
	CrosslinkQuery    seam.PalaceCrosslinkQueryService
	CrosslinkMutation seam.PalaceCrosslinkMutationService
	// IndexCoverage backs palace_index's `coverage` action alone
	// (palace-index-coverage.v1.md). It is a SEPARATE field from Index because the
	// two are separate authorities: Index runs embeddings and owns bytes,
	// IndexCoverage is a read-only projection that owns none. A nil here mounts
	// palace_index with its four run actions and refuses `coverage`, rather than
	// withdrawing the family — see the palaceindex mounter below.
	IndexCoverage seam.PalaceIndexCoverageService
	// Recall backs the whole palace_recall family: both of its actions are reads
	// on this one service (contracts/catalog/palace-recall.v1.md, Wire shape), so
	// unlike palace_graph or palace_index there is no half of the family that
	// survives a nil. A nil here reports the family unavailable at bring-up
	// instead of listing two actions that would both refuse.
	Recall seam.PalaceRecallService
	// Maintenance backs the whole palace_maintenance family: the audit read and
	// the gated repair command are "actions audit and repair on the same
	// services, shapes and native receipt"
	// (contracts/catalog/palace-authority-maintenance.v1.md), one seam service, so
	// a nil withdraws the family rather than serving a listing whose every action
	// refuses.
	Maintenance seam.PalaceMaintenanceService
	// Similarity backs the whole palace_similarity family: "PalaceSimilarityService
	// is query-only, with actions `neighbors` and `stats`"
	// (contracts/catalog/palace-similarity.v1.md, Wire shape) — one seam service for
	// both reads, so there is no half of the family that survives a nil. A nil here
	// reports the family unavailable at bring-up rather than listing two actions that
	// would both refuse, and it specifically must not answer an empty neighborhood:
	// "no caller may conclude 'no similar memories' from a snapshot that failed to
	// load" (that contract's Failure section).
	Similarity seam.PalaceSimilarityService
	// Backup backs the whole palace_backup family: all five actions are methods on
	// the one PalaceBackupService the Store implements directly
	// (contracts/catalog/palace-backup.v1.md, "Identity and wire shape": "The Store
	// implements the service directly at compile time; no second writer, no alternate
	// copier"), so a nil withdraws the family rather than serving a listing whose
	// every action refuses. That withdrawal is load-bearing rather than tidy: an
	// operator who read an empty `list` from an unwired host would believe a recovery
	// path exists that does not, and palace_maintenance's repair gate names a backup
	// receipt this family is the only way to obtain.
	Backup seam.PalaceBackupService
	// Citations backs the whole palace_citations family: all four actions —
	// forward, backlinks, stats and drift — are one method on the one
	// PalaceCitationsService, because the contract names one schema with the action
	// in the payload ("Tool name palace_citations has actions forward, backlinks,
	// stats and drift, using the same shapes", palace-citations.v1.md). There is
	// therefore no half of the family that survives a nil, and a nil withdraws it
	// rather than serving a listing whose every action refuses. The withdrawal is
	// load-bearing: an operator or model reading an empty posting set from an
	// unwired host would conclude nothing cites the memory, and that contract is
	// explicit that "an empty success is distinct from unavailable".
	Citations seam.PalaceCitationsService
	// Bootstrap backs the whole palace_bootstrap family: one action on one service
	// (palace-scoped-bootstrap.v1.md, "the agent tool palace_bootstrap action
	// bootstrap call the same service"), so a nil withdraws the family. That
	// withdrawal is the most load-bearing of the eleven: an orientation with every
	// arm empty is what a surface renders as a fresh, memoryless session, and
	// "absence is reported as absence: bootstrap never concludes 'first session',
	// 'no project memory' or 'nothing waiting' from a source it failed to read."
	Bootstrap seam.PalaceBootstrapService
}

// KnownFamilies returns every family name MountFamilies can mount today,
// sorted, so Admin or a config validator can offer them without importing
// this package's internals.
func KnownFamilies() []string {
	names := make([]string, 0, len(familyMounters))
	for name := range familyMounters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// MountFamilies builds a fresh *tools.Registry containing exactly the
// families named, in the order named, and nothing else — the explicit,
// per-face exposure palace-tool-face.v1.md requires. names is normally a
// face's configured `families` list (palace.tool_face config shape); a name
// this function does not recognize, or whose backing service in deps is
// nil, is reported in unavailable rather than silently dropped, so the face
// owner can refuse to bind or log the gap instead of serving a
// quietly-empty family list.
func MountFamilies(names []string, deps FamilyDeps) (registry *tools.Registry, mounted []string, unavailable []string) {
	registry = tools.NewRegistry()
	for _, name := range names {
		mounter, known := familyMounters[name]
		if !known {
			unavailable = append(unavailable, name)
			continue
		}
		// Fail closed (access_aware.go): a family that is not declared to ask the
		// face gate is refused here, with its cause, and never served ungated.
		if !IsAccessAware(name) {
			unavailable = append(unavailable, notAccessAwareCause(name))
			continue
		}
		if !mounter(registry, deps) {
			unavailable = append(unavailable, name)
			continue
		}
		mounted = append(mounted, name)
	}
	return registry, mounted, unavailable
}
