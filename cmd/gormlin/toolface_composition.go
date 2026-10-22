package main

// toolface_composition.go — how a boot path's Palace surfaces become one face's
// family set. W-native; no quarry provenance, and carrying toolface.go's header by
// reference: that file says what the face IS and how its selection is read, and
// this file is the two functions that fill it.
//
// NAMED SPLIT of toolface.go at the composition boundary, for CLAUDE.md's 300-line
// bound. The citations/bootstrap wiring step took that file to 311 lines, and this
// is the seam that splits cleanly: toolface.go keeps the faceComposition struct
// (the contract: what a face needs and why each member may be zero), the bring-up
// in startToolFace, and the lifetime helpers; this file keeps the two translations
// — windowDeps into a faceComposition, and a faceComposition into the toolface
// package's FamilyDeps. Nothing moved but those two functions, and neither
// changed.
//
// WHY THEY BELONG TOGETHER. They are the two halves of one question: "which
// families does this boot serve?" windowFace is the windowed path's answer and
// headless.go builds the same struct for the other; familyDeps is where either
// answer becomes the set a face mounts. A family wired into palaceComposition and
// forgotten in familyDeps is a family the witness cannot call, so the two sit in
// one file where that omission is visible.

import (
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

// windowFace flattens windowDeps into the window-independent composition, so
// toolface.go stays the one place that knows what a face needs and
// window_normal.go names the face in one line. headless.go builds the same
// struct from its own configuration snapshot.
//
// It takes the whole palaceComposition rather than a member per surface, so a
// surface added to that struct reaches a face without a signature change here —
// which is what stops a windowed face from serving a family a headless face has
// and the reverse (window_normal_palace.go).
func windowFace(d windowDeps, palace *palacestore.Store, index *palacestore.IndexService,
	side palaceComposition) faceComposition {
	return faceComposition{flags: d.flags, revision: d.rev.Revision, dataRoot: d.cfg.DataRoot,
		stored: d.cfg.PalaceToolFaces, configAuthority: d.configAuthority,
		readPermissionTier: facePermissionTierReader(d.configAuthority),
		palace:             palace, index: index, surfaces: side.surfaces, maintenance: side.maintenance,
		similarity: side.similarity, backup: side.backup,
		citations: side.citations, bootstrap: side.bootstrap}
}

// familyDeps carries only the services that actually exist. The nil checks are
// load-bearing, not defensive noise: FamilyDeps' fields are INTERFACES, so
// assigning a nil *palacestore.Store would produce a non-nil interface holding
// a nil pointer, MountFamilies would mount the family as available, and the
// first tools/call would panic instead of reporting the family unavailable.
func (c faceComposition) familyDeps() toolface.FamilyDeps {
	var deps toolface.FamilyDeps
	if c.palace != nil {
		deps.Memory = c.palace
		deps.GraphQuery = c.palace
		deps.GraphMutation = c.palace
		deps.Semantic = c.palace
	}
	if c.index != nil {
		deps.Index = c.index
	}
	// The crosslink halves are already interfaces built by the composition root,
	// which returns nil for both when no store was opened, so they are assigned
	// without a second nil-pointer dance. The graph context service is the same
	// shape: already an interface, nil when no store was opened, and a nil one
	// degrades palace_graph's `context` and `expand` actions only — the family still
	// mounts on query, link and unlink (ruling 23; internal/toolface/families.go).
	deps.CrosslinkQuery = c.surfaces.crosslink
	deps.CrosslinkMutation = c.surfaces.crosslinkOut
	deps.GraphContext = c.surfaces.graphContext
	// Already an interface built by the composition root, nil when no store was
	// opened, so it is assigned without a second nil-pointer dance. A nil here
	// degrades palace_index's `coverage` action only; the family still mounts.
	deps.IndexCoverage = c.maintenance.coverage
	// palace_recall and palace_maintenance. Unlike the two fields above, a nil here
	// withdraws the WHOLE family rather than degrading one action, because each of
	// these families has exactly one backing service
	// (internal/toolface/families.go says so at both fields). recallService() is the
	// nil-pointer guard: the recall service is a concrete *palacestore.RecallService
	// on the wiring struct, so it must not be assigned into this interface directly.
	// The maintenance half is already held as the seam interface.
	deps.Recall = c.surfaces.recall.recallService()
	deps.Maintenance = c.maintenance.maintenance
	// palace_similarity and palace_backup, the eighth and ninth families. Same rule
	// as the two above: a nil withdraws the whole family, because each has exactly
	// one backing service (internal/toolface/families.go says so at both fields).
	// similarity.service is already held as the seam interface by its composer;
	// backupService() is the nil-pointer guard, because the backup service IS the
	// concrete *palacestore.Store and assigning a nil one into this interface field
	// would mount a family whose first call panics (palace_backup.go says why).
	deps.Similarity = c.similarity.service
	deps.Backup = c.backup.backupService()
	// palace_citations and palace_bootstrap, the tenth and eleventh families. Same
	// rule again: a nil withdraws the whole family, because each has exactly one
	// backing service (internal/toolface/families.go says so at both fields). Both go
	// through their accessor rather than the field, for the typed-nil reason
	// palace_backup.go states: the accessor is what keeps a zero wiring value from
	// becoming a non-nil interface whose first call panics instead of the face
	// reporting the family unavailable.
	deps.Citations = c.citations.citationsService()
	deps.Bootstrap = c.bootstrap.bootstrapService()
	return deps
}
