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
// ★ WHY CHANGE DETECTION IS LOAD-BEARING, NOT AN OPTIMISATION.
// config.Authority delivers EVERY snapshot to every consumer, including the
// unchanged one the once-per-second refresh reads (cmd/gormlin/config_live.go
// startConfigRefresh -> Authority.Read -> refreshConsumers). Reconciling on
// delivery rather than on change would be a per-second walk of every face, and
// the diagnostics would fill with receipts describing no operator action. So this
// consumer compares against the list the faces are currently serving and does
// nothing when they match.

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
// applied is the list the faces actually came up with, which is the baseline the
// first delivered snapshot is compared against. Seeding it from the faces rather
// than from the stored value is what implements CLAUDE.md's "startup flags are
// not silently re-applied" in BOTH directions: a face that came up from
// --tool-face is reconciled the moment the stored list differs from what it is
// serving, and faces that came up from the stored list are not touched by the
// delivery of that same list.
func watchToolFaceConfig(authority *config.Authority, set *toolface.FaceSet,
	applied []seam.FaceConfig, log *slog.Logger) {
	if authority == nil || set == nil {
		return
	}
	authority.SubscribeConsumer("palace-tool-face", toolFaceRebinder(set, applied, log))
}

// toolFaceRebinder is the consumer function. It is separate from the subscription
// so a test can drive snapshots through it directly, without a ledger.
//
// The closure owns `applied`, and only this callback writes it. config.Authority
// dispatches consumers serially from one goroutine (internal/config/consumers.go),
// so there is no lock here and none is needed; a second writer would need one.
func toolFaceRebinder(set *toolface.FaceSet, applied []seam.FaceConfig,
	log *slog.Logger) func(config.Snapshot) error {
	if log == nil {
		log = slog.Default()
	}
	applied = config.ClonePalaceToolFaces(applied)
	return func(snapshot config.Snapshot) error {
		wanted := snapshot.Config.PalaceToolFaces
		if !config.PalaceToolFacesChanged(applied, wanted) {
			return nil
		}
		// Recorded BEFORE the attempt, and at debug rather than as a receipt: the
		// receipts are the faces' own, which are the only thing that knows the
		// address actually bound. This line is what makes the decision traceable
		// through `gormlin --debug=palace.toolface` without a source read.
		log.Debug("palace tool face list changed",
			"module", string(seam.ModulePalaceToolFace), "operation", "config_apply",
			"config_revision", snapshot.Revision, "serving_faces", len(applied), "requested_faces", len(wanted))

		if err := set.Apply(wanted, snapshot.Revision, "configuration"); err != nil {
			// Each face logged its own refusal and kept what it could serve, and
			// the faces that did apply are live. `applied` is NOT advanced, so the
			// next revision carrying the same bad value is still seen as a change
			// and refused again in the operator's sight, rather than silently
			// accepted as the new baseline. The error is returned so the apply
			// receipt carries a consumer error: an edit that could not be fully
			// applied is not a clean save.
			return err
		}
		applied = config.ClonePalaceToolFaces(wanted)
		return nil
	}
}
