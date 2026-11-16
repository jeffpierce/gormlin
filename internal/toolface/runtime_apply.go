// Gormlin-native; nothing ported.
//
// runtime_apply.go is the live-edit half of one face's lifecycle. A configuration
// edit reaches the face as one desired FaceConfig and is split into the two
// things it can mean:
//
//   - ACCESS ONLY: the face swaps its validated access snapshot atomically
//     (Server.SetAccess). The listener is not touched; the next call decides with
//     the new table.
//   - FAMILIES ONLY: the face swaps its registry in place and reconciles its
//     advertised tools (runtime_families.go). The listener is not touched and
//     connected clients stay connected; a listening client is told the list
//     changed.
//   - LISTEN, HOOK, LABEL, ROLE, REMOTE or ENABLED (with or without families):
//     the rebind path stops the listener, binds the new one, and restores the
//     old one if that fails.
//
// The rule that holds in every outcome: the ACTIVE access is the latest
// validated edit. Access is applied to the running server FIRST, before the
// listener is touched, so a rebind that fails and rolls back to the old listener
// is still serving with the new, possibly narrower, table. An edit whose access
// table is itself invalid is refused whole and the previous table stays active;
// configuration validation refuses such an edit before it gets here.
package toolface

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// structureKey is every field of a face that changes the LISTENER (as opposed to
// its access table). Two faces with the same key need no rebind.
func structureKey(face seam.FaceConfig) string {
	return fmt.Sprintf("id=%s|enabled=%t|label=%s|listen=%s|hook=%t|families=%s|role=%s|remote=%t",
		face.ID, face.Enabled, face.Label, face.ListenAddress(), face.HookEnabled,
		strings.Join(face.Families, ","), face.Role, face.AllowRemote)
}

// Apply reconciles the running face with one desired configuration. It is the
// entry for a configuration delivery: an unchanged delivery touches nothing, an
// access-only edit swaps the table, a families-only edit swaps the registry,
// and anything else rebinds.
//
// A nil return means the face now matches the desired configuration (or nothing
// needed to change). A non-nil return is the exact refusal; the face keeps
// serving what it could, and its active access is still the latest validated
// table.
func (r *Runtime) Apply(face seam.FaceConfig, revision uint64, source string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.applyLocked(cloneFace(face), revision, source)
}

// Rebind is the FORCED path: it applies the access table first, exactly as
// Apply does, and then stops and re-binds the listener even when nothing that
// shapes the listener changed (a face on an ephemeral port gets a new port).
// Use Apply for a configuration delivery.
func (r *Runtime) Rebind(face seam.FaceConfig, revision uint64, source string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	face = cloneFace(face)
	if err := r.applyAccessLocked(face, revision, source); err != nil {
		return err
	}
	return r.rebindLocked(face, revision, source)
}

// applyAccessLocked is step one of every edit: refuse a face whose id changed or
// whose access table is invalid (the previous table stays active), then swap the
// table onto the running server if it differs.
func (r *Runtime) applyAccessLocked(face seam.FaceConfig, revision uint64, source string) error {
	if r.cfg.Face.ID != "" && face.ID != r.cfg.Face.ID {
		err := fmt.Errorf("tool face id cannot change in place (%q to %q); remove the face and add a new one",
			r.cfg.Face.ID, face.ID)
		r.faceLog().Warn("tool face edit refused", "receipt", true, "cause", err.Error(), "config_revision", revision, "effect", "previous_face_config_still_active")
		return err
	}
	if err := face.Access.Validate(); err != nil {
		r.faceLog().Warn("tool face access edit refused; previous access still active", "effect", "previous_access_still_active", "receipt", true,
			"cause", err.Error(), "active_access", accessSummary(r.cfg.Face.Access), "config_revision", revision)
		return err
	}
	if !accessEqual(r.cfg.Face.Access, face.Access) {
		r.swapAccessLocked(face.Access, revision, source)
	}
	return nil
}

func (r *Runtime) applyLocked(face seam.FaceConfig, revision uint64, source string) error {
	// 1. Access first, whatever the rest of the edit does.
	if err := r.applyAccessLocked(face, revision, source); err != nil {
		return err
	}

	// 2. Then the listener, only if something it is built from changed.
	reference := r.cfg.Face
	if r.hasServing {
		reference = r.serving
	}
	same := structureKey(reference) == structureKey(face)
	switch {
	case face.Enabled && r.state.Serving && same:
		return nil
	case !face.Enabled && !r.state.Serving && same:
		return nil
	case face.Enabled && r.state.Serving && r.server != nil && familiesOnlyEdit(reference, face):
		// Only the families changed: swapped in place, no rebind
		// (runtime_families.go).
		return r.swapFamiliesLocked(face, revision, source)
	case r.failedKey == failureKey(face, revision):
		// This exact edit already failed at this revision. Retrying on every
		// delivery of an unchanged snapshot would stop and re-bind a working
		// listener once a second; the failure is reported again instead.
		r.faceLog().Debug("tool face edit already refused at this revision; not retried",
			"config_revision", revision, "cause", r.failedErr)
		return r.failedErr
	default:
		return r.rebindLocked(face, revision, source)
	}
}

// swapAccessLocked publishes a validated access table to the running server and
// to the face's state. No listener is touched.
func (r *Runtime) swapAccessLocked(access seam.PalaceFaceAccess, revision uint64, source string) {
	previous := r.cfg.Face.Access
	if r.server != nil {
		// Validated by the caller, so this cannot refuse; the error is surfaced
		// anyway rather than assumed away.
		if err := r.server.SetAccess(access, revision); err != nil {
			r.faceLog().Warn("tool face access swap refused", "effect", "previous_access_still_active", "receipt", true, "cause", err.Error())
			return
		}
	}
	r.cfg.Face.Access = access.Clone()
	r.state.Access = access.Clone()
	r.state.ConfigRevision, r.state.Source = revision, source
	hookWasServed := r.state.HookEnabled
	r.refreshHookStateLocked()
	r.faceLog().Info("tool face access swapped", "receipt", true, "rebind", false,
		"serving", r.state.Serving, "previous_access", accessSummary(previous),
		"active_access", accessSummary(access), "config_revision", revision)
	if hookWasServed && !r.state.HookEnabled {
		r.faceLog().Warn("tool face hook closed: a database on this face now has access none", "effect", "hook_endpoint_closed", "receipt", true,
			"active_access", accessSummary(access), "config_revision", revision)
	}
}

// rebindLocked stops the live listener, binds the desired one, and restores the
// previous listener when the new one cannot come up. The previous server object
// already carries the latest access (applyLocked swapped it first), so a restore
// never revives a broader table.
func (r *Runtime) rebindLocked(face seam.FaceConfig, revision uint64, source string) error {
	previous := r.state
	previousServer, previousListening := r.server, r.listening
	previousFace, hadServing := r.serving, r.hasServing
	previousFam, previousHook := r.famUnavailable, r.hookWired
	latestAccess := face.Access.Clone()

	// Validate before stopping anything: a refused address must not cost the
	// operator the face they already had.
	if face.Enabled {
		if err := seam.ValidateFaceBind(face); err != nil {
			r.faceLog().Warn("tool face rebind refused; previous listener still serving", "effect", "previous_listener_still_serving", "receipt", true,
				"requested", face.ListenAddress(), "serving", previous.Address, "cause", err.Error(),
				"active_access", accessSummary(r.cfg.Face.Access), "config_revision", revision)
			r.noteFailureLocked(face, revision, err)
			return err
		}
	}

	if previousListening.Stop != nil {
		previousListening.Stop()
	}
	r.server, r.listening = nil, Listening{}
	r.hasServing = false
	r.cfg.Face, r.cfg.ConfigRevision, r.cfg.Source = face, revision, source
	r.state = seam.FaceState{
		Configured:      face.Enabled,
		ID:              face.ID,
		Label:           face.Identity(),
		Access:          latestAccess.Clone(),
		Listen:          face.ListenAddress(),
		Role:            face.Role,
		AllowRemote:     face.AllowRemote,
		Families:        face.Families,
		HookEnabled:     face.HookEnabled,
		ConfigRevision:  revision,
		Source:          source,
		PreviousAddress: previous.Address,
	}
	if !face.Enabled {
		r.failedKey, r.failedErr = "", nil
		r.faceLog().Info("tool face stopped by configuration", "receipt", true,
			"previous_address", previous.Address, "config_revision", revision)
		return nil
	}
	err := r.bindLocked()
	if err == nil {
		r.failedKey, r.failedErr = "", nil
		r.faceLog().Info("tool face rebound", "receipt", true,
			"previous_address", previous.Address, "address", r.state.Address, "config_revision", revision)
		return nil
	}

	// The new listener did not come up.
	r.noteFailureLocked(face, revision, err)
	if previousServer == nil || !previous.Serving {
		return err
	}
	restored, restoreErr := previousServer.Start(previous.Address)
	if restoreErr != nil {
		r.faceLog().Error("tool face rebind failed and the previous listener could not be restored", "effect", "face_not_serving", "receipt", true,
			"requested", face.ListenAddress(), "previous", previous.Address,
			"cause", fmt.Sprintf("%v; restore: %v", err, restoreErr))
		return err
	}
	// Back on the previous listener, with the previous families and hook, but
	// with the LATEST access: cfg.Face describes what is live plus that table.
	r.server, r.listening = previousServer, restored
	r.serving, r.hasServing = previousFace, hadServing
	r.famUnavailable, r.hookWired = previousFam, previousHook
	r.cfg.Face = cloneFace(previousFace)
	r.cfg.Face.Access = latestAccess.Clone()
	r.cfg.ConfigRevision, r.cfg.Source = previous.ConfigRevision, previous.Source
	r.state = previous
	r.state.Access = latestAccess.Clone()
	r.state.Cause = fmt.Sprintf("rebind to %s failed (%v); the previous listener is still serving, with the access saved at revision %d",
		face.ListenAddress(), err, revision)
	r.refreshHookStateLocked()
	r.faceLog().Warn("tool face rebind failed; previous listener restored", "effect", "previous_listener_still_serving", "receipt", true,
		"requested", face.ListenAddress(), "serving", previous.Address, "cause", err.Error(),
		"active_access", accessSummary(latestAccess), "config_revision", revision)
	return err
}
