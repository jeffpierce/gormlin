package main

// toolface_config.go — the live-edit half of `palace_tool_faces`: the
// configuration-authority consumer that turns an operator's edit of the stored
// face list into internal/toolface's FaceSet.Apply.
//
// W-native; no quarry provenance. The quarry's MCP server had no rebind path at
// all (quarry internal/mcp/server/http.go @ db473fe6225d9a91db429be4e9971df576db17d7
// bound a fixed port at setup and never rebound), so there is nothing to lift.
//
// Named split of cmd/gormlin/toolface.go at the consumer boundary, for CLAUDE.md's
// 300-line bound. toolface.go composes and starts the faces; this file is the one
// place that decides whether a delivered snapshot is a real edit.
//
// What an edit does, decided inside the FaceSet and not here:
//
//   - an access-only edit to one face swaps that face's validated gate and policy
//     snapshot atomically, with NO listener rebind;
//   - a listen, families, hook, label or enabled edit rebinds only that face;
//   - a face added to the list starts alone, a face removed from it stops alone;
//   - a rebind that fails keeps the previous listener serving, and the active
//     access is still the latest validated table (internal/toolface/runtime_apply.go).
//
// ★ WHY THE CONSUMER COMPARES STORED LISTS.
// config.Authority delivers every new revision to every consumer, including a
// revision from an edit that did not touch palace_tool_faces (internal/config/
// consumers.go). Only an edit of the stored list is a selection edit. So this
// consumer compares each delivered palace_tool_faces with the stored list it last
// saw and does nothing when they match: a face that came up from --tool-face
// keeps serving through unrelated edits, and no revision walks the faces unless
// the operator changed them.

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

// watchToolFaceConfig subscribes the reconcile consumer. authority or set nil is
// a valid unwatched state (the face tests, and any composition with no authority):
// the faces keep serving their startup selection and nothing claims otherwise.
//
// stored is the palace_tool_faces list this boot read, the baseline the first
// delivered snapshot is compared against. Only an edit of that list reaches the
// faces; a revision that changed another setting carries the same list and
// touches nothing. Faces that came up from the stored list are therefore left
// alone, and a face that came up from --tool-face keeps serving until the
// operator edits palace_tool_faces (CLAUDE.md: "Later explicit live edits may
// change the selection; startup flags are not silently re-applied").
func watchToolFaceConfig(authority *config.Authority, set *toolface.FaceSet,
	stored []seam.FaceConfig, log *slog.Logger) {
	if authority == nil || set == nil {
		return
	}
	// The subscription ends when the set closes, so a closed set's consumer never
	// outlives it (a failed composition that is retried, or shutdown before the
	// configuration authority stops).
	set.OnClose(authority.SubscribeConsumer("palace-tool-face", toolFaceRebinder(set, stored, log)))
}

// toolFaceRebinder is the consumer function. It is separate from the subscription
// so a test can drive snapshots through it directly.
//
// The closure owns `stored`, and only this callback writes it. config.Authority
// dispatches consumers serially from one goroutine (internal/config/consumers.go),
// so there is no lock here and none is needed; a second writer would need one.
func toolFaceRebinder(set *toolface.FaceSet, stored []seam.FaceConfig,
	log *slog.Logger) func(config.Snapshot) error {
	if log == nil {
		log = slog.Default()
	}
	stored = config.ClonePalaceToolFaces(stored)
	return func(snapshot config.Snapshot) error {
		wanted := snapshot.Config.PalaceToolFaces
		if !config.PalaceToolFacesChanged(stored, wanted) {
			return nil
		}
		// Recorded BEFORE the attempt, and at debug rather than as a receipt: the
		// receipts are the faces' own, which are the only thing that knows the
		// address actually bound. This line is what makes the decision traceable
		// through `gormlin --debug=palace.toolface` without a source read.
		log.Debug("palace tool face list changed",
			"module", string(seam.ModulePalaceToolFace), "operation", "config_apply",
			"config_revision", snapshot.Revision, "previous_faces", len(stored), "requested_faces", len(wanted))

		if err := set.Apply(wanted, snapshot.Revision, "configuration"); err != nil {
			// Each face logged its own refusal and kept what it could serve, and
			// the faces that did apply are live. `stored` is NOT advanced, so the
			// next revision carrying the same bad value is still seen as a change
			// and refused again in the operator's sight, rather than silently
			// accepted as the new baseline. The error is non-blocking: the apply
			// receipt carries it as a consumer error, and every other reader of
			// the configuration keeps working, because a face that cannot bind
			// leaves its previous listener (or no listener) and nothing else.
			return &config.NonBlockingConsumerError{Err: err}
		}
		stored = config.ClonePalaceToolFaces(wanted)
		return nil
	}
}
