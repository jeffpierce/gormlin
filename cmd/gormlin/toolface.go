package main

// toolface.go — the Palace tool face's launch flags and startup wiring
// (palace-tool-face.v1.md; prime's seam rulings 26/46/50 of 2026-09-21).
// Composition only: it reads the face's selection, mounts exactly the families
// that selection names over the Palace seam services window_normal.go already
// built, binds one listener synchronously, and reports the EFFECTIVE
// address through the face's own diagnostics module and through
// gormlin.host.ready.v1 for the Admin > Integrations row.
//
// R50/config: `palace_tool_faces` IS the configuration authority's field (a LIST
// of faces, one per client, each with its own listener and database access
// table; internal/config/palace_tool_faces.go, docs/contracts/palace-face-access.md
// section 3). The legacy single `palace.tool_face` object is migrated into that
// list inside internal/config. This file is the list's reader, and the
// precedence is CLAUDE.md's: "Launch flags seed the same configuration
// authority used by Admin, AI, and watched-file edits. Later explicit live edits
// may change the selection; startup flags are not silently re-applied."
//
//	--tool-face given    -> ONE face from the flags (default read access),
//	                        source "launch-flag"; the stored list is not merged.
//	no flag              -> the stored palace_tool_faces, source "configuration".
//	a later live edit    -> FaceSet.Apply, source "configuration" (toolface_config.go):
//	                        an access-only edit swaps that face's gate with no
//	                        rebind, a listen/families/hook edit rebinds only that
//	                        face, and an added or removed face starts or stops alone.
//
// A receipt therefore names the source it actually read and never claims a
// stored value it did not, and a restart does not re-apply a startup flag over a
// live edit made since.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

// faceComposition is every input one tool face needs, with no window in it.
// window_normal.go (windowed) and headless.go (`--no-window`) both build one of
// these and call the SAME startToolFace below, so there is exactly one face
// construction in the product and a headless face cannot drift from a windowed
// one. The gap this shape closes is measured in
// docs/claude-code-palace-witness-r77-2026-09-21.md: `--no-window` took a boot
// branch that never opened a Palace store and never called startToolFace at
// all, so `--tool-face` parsed, validated, and then bound nothing.
type faceComposition struct {
	// flags is the launch selection (--tool-face, --tool-face-families,
	// --tool-face-label, --tool-face-hook), already validated by
	// validateToolFaceFlags at the top of main.
	flags cliFlags
	// revision and dataRoot are the configuration snapshot this face is built
	// under: the revision every receipt reports, and the root its spill
	// directory hangs off.
	revision uint64
	dataRoot string
	// stored is this revision's palace_tool_faces list, read when no
	// --tool-face flag was given. Its zero value is no faces, so a composition
	// that does not set it behaves exactly as before the list landed.
	stored []seam.FaceConfig
	// configAuthority is what makes a LIVE edit of palace.tool_face reach the
	// running face (toolface_config.go). Nil is a valid state — the face tests
	// and any path with no authority yet — and means a face that binds once from
	// its startup selection and is never rebound, which is honest rather than
	// silent: the receipt still names its source and its effective address.
	configAuthority *config.Authority
	// readPermissionTier is evaluated once per call from the live authority.
	readPermissionTier toolface.PermissionTierReader
	// permissions is installed late by wireNormalPermissions; nil in headless.
	permissions *toolface.FacePermissions
	// palace, index and surfaces are the Palace side. Each may be nil or zero — a
	// host with no configured Palace directory is a real state — and a nil one
	// yields an unavailable family rather than a mounted handler. surfaces
	// carries the recall/whiff wiring and the crosslink reader, both built once
	// by the composition root (palace_recall.go, palace_crosslink.go).
	palace   *palacestore.Store
	index    *palacestore.IndexService
	surfaces palaceSurfaces
	// maintenance is the audit/repair service and the index-coverage projection
	// (palace_maintenance.go). Both halves reach a face: the coverage projection
	// backs palace_index's `coverage` action, and the audit/repair service backs
	// the whole palace_maintenance family. A zero value is a valid unwired state —
	// the action reports its own unavailability and the family is reported
	// unavailable at bring-up.
	maintenance palaceMaintenanceWiring
	// similarity and backup are the two families this round added
	// (palace_similarity.go, palace_backup.go). Each backs a WHOLE family with one
	// seam service, so a zero value here is a family reported unavailable at
	// bring-up rather than a listing whose every action refuses — and for backup
	// that withdrawal is load-bearing: an empty `list` from an unwired host reads
	// as "no backups taken" when the truth is "this host cannot back up".
	similarity palaceSimilarityWiring
	backup     palaceBackupWiring
	// citations and bootstrap are the tenth and eleventh families
	// (palace_citations.go, palace_bootstrap.go). Each backs a WHOLE family with one
	// seam service, so a zero value here is a family reported unavailable at bring-up
	// rather than a listing whose every action refuses — and for both of them that
	// withdrawal is load-bearing in the same way backup's is. An empty posting set
	// from an unwired citations family reads as "nothing cites this memory", and an
	// orientation with every arm empty from an unwired bootstrap family reads as
	// "first session"; both contracts forbid exactly that conclusion being drawn
	// from a source that was never read.
	citations palaceCitationsWiring
	bootstrap palaceBootstrapWiring
}

// startToolFace brings the face up beside the Palace services it serves. It
// never fails boot: a configured face that could not bind is reported as an
// ERROR receipt and as a failed state on the Admin row, which is what an
// operator needs in order to fix it — the contract's requirement is that the
// refusal is synchronous at bring-up and reported, not that the host dies with
// it. A face that is not configured is silent.
func startToolFace(c faceComposition, log *slog.Logger) *toolface.FaceSet {
	// Ruling 70 made the no-face path emit a receipt, so this path now logs where it
	// used to return in silence, and every caller that passed nil (the headless face
	// tests, and any composition with no logger yet) would panic on it. The default
	// logger is the honest substitute: the receipt exists either way.
	if log == nil {
		log = slog.Default()
	}
	faces, source := toolFaceSelection(c.flags, c.stored)
	if len(faces) == 0 {
		// Nothing is watching either: a live edit that ENABLES a face asks for a
		// listener this boot never composed the deps for, and binding one from a
		// consumer callback would produce a face with no Palace services behind
		// it. Enabling a face is a restart — ruling 70 confirms this code stands.
		//
		// RULING 70's OTHER HALF: "The Admin panel and the config authority's reply
		// must SHOW that state ('takes effect at next start') rather than silently
		// accept the edit." Returning nil here was the silence. Both halves are
		// closed in these three lines: the composition fact reaches the
		// configuration authority, which appends the note to the receipt of an
		// enabling edit (internal/config/palace_tool_face_next_start.go), and the
		// bring-up receipt states it too, so an operator reading the log of a
		// no-face boot learns what a later enable will and will not do without
		// having to make the edit to find out.
		reportToolFaceRuntime(c.configAuthority, false)
		log.Info("palace tool face receipt", "module", string(seam.ModulePalaceToolFace), "receipt", true,
			"stage", "tool-face-not-composed", "enabled", false, "source", source,
			"live_enable_effect", config.PalaceToolFaceNextStartNote)
		return nil
	}
	// A face WAS composed. It is reported before Start, because a bind that fails
	// still has Palace services behind it and is rebindable live — which is exactly
	// why watchToolFaceConfig below is registered on the failure path too, and why an
	// enabling edit on this boot must NOT be told it takes effect at next start.
	reportToolFaceRuntime(c.configAuthority, true)
	// The hook handler is built by a factory, once per face that turns the hook
	// on, so a live edit that enables it later has a handler to mount. It returns
	// http.Handler, not *HookHandler: a typed nil pointer in an interface reads as
	// "a hook is wired" and panics on the first request.
	//
	// The whiff block is served by the real internal/palace whiff pipeline over
	// the real recall service (palace_recall.go). A nil WhiffService still renders
	// the keyframe block and no whiff block, which is the contract's independent
	// per-block degradation: that is what a face with no Palace store gets, not a
	// silent gap. The 16-byte minimum prompt length, the per-session habituation
	// window and the rendered-hit format are the face's own
	// (internal/toolface/hook.go); nothing is restated here. A face whose access
	// has a database at none never serves the hook, whatever this factory builds
	// (internal/toolface/runtime.go).
	hookFactory := func() http.Handler {
		return toolface.NewHookHandler(toolface.HookOptions{Whiff: c.surfaces.recall.whiffService()})
	}
	set, err := toolface.StartSet(toolface.SetConfig{
		Deps:               c.familyDeps(),
		ReadPermissionTier: c.readPermissionTier,
		RoleTools:          faceRoleTools(c.palace),
		Permissions:        c.permissions,
		HookFactory:        hookFactory,
		Name:               "gormlin-palace",
		Version:            version,
		SpillDir:           faceSpillDir(c.dataRoot),
		Log:                log,
	}, faces, c.revision, source)
	if err != nil {
		// Each face already logged its own refusal with its own cause; this is the
		// one line that says the LIST did not fully come up, and that its siblings
		// are unaffected.
		log.Error("tool faces did not all come up", "effect", "some_tool_faces_unavailable", "module", string(seam.ModulePalaceToolFace), "receipt", true,
			"faces", len(faces), "source", source, "cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
	}
	// Watch palace_tool_faces for a live edit. Registered even when a bind
	// failed, because fixing a bad address by editing the configuration is
	// exactly what an operator staring at that ERROR receipt needs to be able to
	// do without a restart. The baseline is the stored list this boot read, not
	// the faces it serves, so a --tool-face face is replaced only by an edit of
	// that list.
	watchToolFaceConfig(c.configAuthority, set, c.stored, log)
	return set
}

// facePermissionTierReader resolves the Admin choice from an accepted config
// read each time a face calls a tool. The face has no conversation or agent
// override, and a missing authority is a read error rather than a full tier.
func facePermissionTierReader(authority *config.Authority) toolface.PermissionTierReader {
	return func(ctx context.Context) (seam.ResolvedPermissionTier, error) {
		if authority == nil {
			return seam.ResolvedPermissionTier{}, errors.New("configuration authority is unavailable")
		}
		view, err := authority.ReadConfig(ctx)
		if err != nil {
			return seam.ResolvedPermissionTier{}, err
		}
		return seam.ResolvePermissionTier("", "", view.General.DefaultPermissionTier,
			seam.ConfigRevisionInt(int64(view.Revision)))
	}
}

// reportToolFaceRuntime hands the configuration authority the one composition fact
// it cannot observe for itself: whether THIS boot composed a face runtime (ruling
// 70). A nil authority reports nothing, which leaves the authority in its
// "unreported" state rather than its "no face" state — the two are different
// claims, and internal/config/palace_tool_face_next_start.go adds the note only for
// the second.
func reportToolFaceRuntime(authority *config.Authority, present bool) {
	if authority == nil {
		return
	}
	authority.SetPalaceToolFaceRuntimePresent(present)
}

// toolFaceReadyStates is the gormlin.host.ready.v1 tool_faces member: every
// face's own observable state (id, ACTIVE access, address, cause), or nil when no
// face was composed, so the Admin rows can tell "not set up" from "set up and not
// serving" without inventing either.
func toolFaceReadyStates(set *toolface.FaceSet) []seam.FaceState {
	if set == nil {
		return nil
	}
	return set.States()
}

// toolFaceReadyState is the legacy gormlin.host.ready.v1 tool_face member: the
// FIRST face's state, kept so a page that still reads the single member keeps
// working until it reads tool_faces. Nil when no face was composed.
func toolFaceReadyState(set *toolface.FaceSet) *seam.FaceState {
	states := toolFaceReadyStates(set)
	if len(states) == 0 {
		return nil
	}
	return &states[0]
}

// closePalaceOwners releases everything composed around the Palace store, in
// dependency order: the face that serves it first, then the index service, then
// the store. Both the composition error path and the ordinary shutdown call it,
// so the face cannot be left accepting on a port after its store has closed.
func (n *windowNormal) closePalaceOwners() error {
	if n == nil {
		return nil
	}
	n.toolFace.Close()
	n.palaceBootstrap.close()
	var result error
	if n.palaceIndex != nil {
		result = errors.Join(result, n.palaceIndex.Close())
	}
	if n.palace != nil {
		result = errors.Join(result, n.palace.Close())
	}
	return result
}

// faceSpillDir is <DataRoot>/toolface-spill: per-call scratch for an
// over-budget result, swept after 24 hours by the face itself. It is created
// lazily by the first spill, so a face that never overflows leaves no directory.
// It takes the root rather than windowDeps so the headless path computes the
// same path from the same configuration value.
func faceSpillDir(dataRoot string) string {
	if dataRoot == "" {
		return ""
	}
	return filepath.Join(dataRoot, "toolface-spill")
}
