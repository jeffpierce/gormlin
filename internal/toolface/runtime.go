// W-native; no quarry provenance.
// reference only: gormlin-app internal/mcp/server/http.go and
// cmd/gormlin/setup_mcpserver.go @ db473fe6225d9a91db429be4e9971df576db17d7,
// where bring-up bound a fixed port with no reported address, no state anyone
// could read back, and no rebind path at all.
//
// runtime.go is ONE face's lifecycle: validate, mount exactly the configured
// families, bind synchronously, report the address actually bound, and expose
// one observable seam.FaceState for the diagnostics receipt and the Admin >
// Integrations row. A host runs a list of faces (face_set.go), each with its own
// Runtime, listener, policy, gate and writer stamp. Live edits are runtime_apply.go.
// It owns no durable bytes and writes none; a failed bring-up is a reported
// state with a cause, never a silent one.
package toolface

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Runtime is one running (or explicitly not running) face.
type Runtime struct {
	mu        sync.Mutex
	cfg       RuntimeConfig
	server    *Server
	listening Listening
	state     seam.FaceState
	log       *slog.Logger

	// serving is the configuration the LIVE listener was bound with, kept
	// apart from cfg.Face so a failed rebind can leave the old listener up while
	// the active ACCESS still follows the latest validated edit.
	serving    seam.FaceConfig
	hasServing bool
	// famUnavailable and hookWired are the bind-time facts state.Unavailable and
	// state.HookEnabled are derived from, so an access swap can recompute the
	// hook entry without a rebind.
	famUnavailable []string
	hookWired      bool
	// failedKey/failedErr remember the last refused attempt so the once-per-second
	// configuration refresh does not re-stop and re-bind a listener for an edit
	// that already failed at this revision.
	failedKey string
	failedErr error
}

// Start brings one face up. It returns a Runtime in every case, because a
// configured face that could not bind is a state an operator must be able to
// read; err is non-nil exactly when this face is configured and not serving.
//
// Binding is SYNCHRONOUS: an occupied port or a refused address is an error
// here at bring-up, with the cause in the returned Runtime's state, rather than
// a background log line after boot has claimed success.
func Start(cfg RuntimeConfig) (*Runtime, error) {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	cfg.Face = cloneFace(cfg.Face)
	r := &Runtime{cfg: cfg, log: log}
	r.state = seam.FaceState{
		Configured:     cfg.Face.Enabled,
		ID:             cfg.Face.ID,
		Label:          cfg.Face.Identity(),
		Access:         cfg.Face.Access.Clone(),
		Listen:         cfg.Face.ListenAddress(),
		Role:           cfg.Face.Role,
		AllowRemote:    cfg.Face.AllowRemote,
		Families:       cfg.Face.Families,
		HookEnabled:    cfg.Face.HookEnabled,
		ConfigRevision: cfg.ConfigRevision,
		Source:         cfg.Source,
	}
	if !cfg.Face.Enabled {
		// Not configured is not a failure and not a receipt: an unconfigured
		// face is the default, and saying so once at debug is enough.
		r.faceLog().Debug("tool face not enabled", "config_revision", cfg.ConfigRevision)
		return r, nil
	}
	if err := r.bindLocked(); err != nil {
		r.noteFailureLocked(cfg.Face, cfg.ConfigRevision, err)
		return r, err
	}
	return r, nil
}

// refuseLocked records a bring-up refusal: not serving, with the exact cause.
func (r *Runtime) refuseLocked(message string, err error, attrs ...any) error {
	r.state.Serving = false
	r.state.Address = ""
	r.state.Cause = err.Error()
	r.faceLog().Error(message, append([]any{"receipt", true, "cause", err.Error(),
		"config_revision", r.cfg.ConfigRevision}, attrs...)...)
	return err
}

// bindLocked validates, mounts and binds r.cfg.Face. The caller holds no lock
// on first bring-up (nothing else can reach r yet) and holds r.mu on a rebind.
func (r *Runtime) bindLocked() error {
	face := r.cfg.Face
	address := face.ListenAddress()
	if face.ID == "" {
		return r.refuseLocked("tool face refused: no face id", errors.New(
			"tool face has no id; set palace_tool_faces[].id so its writes and refusals can name it"))
	}
	if err := face.Access.Validate(); err != nil {
		return r.refuseLocked("tool face access refused", err, "access", accessSummary(face.Access))
	}
	if err := seam.ValidateFaceBind(face); err != nil {
		return r.refuseLocked("tool face address refused", err, "address", address)
	}

	if face.Role == "" || r.cfg.RoleTools == nil {
		return r.refuseLocked("tool face refused: no role", errors.New(
			"tool face names no role; set palace_tool_faces[].role to the standing agent whose tools it serves"))
	}

	registry, mounted, unavailable := MountFamilies(face.Families, r.cfg.Deps)
	r.state.Families = mounted
	r.famUnavailable = unavailable
	if len(unavailable) > 0 {
		// Reported, never silently skipped: a face serving fewer families than
		// its configuration names is a fact the operator has to be able to see.
		r.faceLog().Warn("tool face family unavailable", "effect", "family_tools_not_served", "receipt", true,
			"unavailable", unavailable, "mounted", mounted)
	}

	if r.cfg.Permissions != nil {
		registry.SetPermissions(r.cfg.Permissions, r.cfg.Permissions.Risk)
	}
	var hook http.Handler
	if face.HookEnabled {
		hook = r.cfg.Hook
		if hook == nil && r.cfg.HookFactory != nil {
			hook = r.cfg.HookFactory()
		}
		if hook == nil {
			r.faceLog().Warn("tool face hook enabled with no hook handler wired", "effect", "hook_endpoint_not_served", "receipt", true)
		}
	}
	r.hookWired = hook != nil

	server := New(Options{
		Name:               r.cfg.Name,
		Version:            r.cfg.Version,
		Instructions:       r.cfg.Instructions,
		Label:              face.Identity(),
		FaceID:             face.ID,
		Access:             face.Access,
		ConfigRevision:     r.cfg.ConfigRevision,
		Registry:           registry,
		Policy:             NewPolicy(face, mounted),
		ReadPermissionTier: r.cfg.ReadPermissionTier,
		Role:               face.Role,
		RoleTools:          r.cfg.RoleTools,
		Permissions:        r.cfg.Permissions,
		AllowRemote:        face.AllowRemote,
		Families:           mounted,
		SpillDir:           r.cfg.SpillDir,
		Hook:               hook,
		Log:                r.log,
	})
	listening, err := server.Start(address)
	if err != nil {
		return r.refuseLocked("tool face could not bind", err,
			append([]any{"address", address}, holderAttrs(err, address)...)...)
	}

	r.server = server
	r.listening = listening
	r.serving = cloneFace(face)
	r.hasServing = true
	r.state.Serving = true
	r.state.Address = listening.Address
	r.state.Cause = ""
	r.refreshHookStateLocked()
	// The EFFECTIVE address, reported and never assumed: a face configured with
	// port 0 tells the operator the port it got.
	r.faceLog().Info("tool face ready", "receipt", true,
		"address", listening.Address, "configured", address,
		"families", mounted, "hook", r.state.HookEnabled, "config_revision", r.cfg.ConfigRevision,
		"access", accessSummary(face.Access))
	return nil
}

// refreshHookStateLocked derives state.Unavailable and state.HookEnabled from
// the bind-time facts and the ACTIVE access. The hook is never served while any
// database resolves to none; configuration validation refuses that pairing too,
// and this is the runtime's own double-check, reported as a cause.
func (r *Runtime) refreshHookStateLocked() {
	face := r.cfg.Face
	r.state.Unavailable = append([]string(nil), r.famUnavailable...)
	r.state.HookEnabled = false
	if !face.HookEnabled {
		return
	}
	switch {
	case face.Access.HasNone():
		r.state.Unavailable = append(r.state.Unavailable,
			"hook (refused: a database on this face has access none)")
	case !r.hookWired:
		r.state.Unavailable = append(r.state.Unavailable, "hook")
	default:
		r.state.HookEnabled = true
	}
}

// State returns this face's observable state for the diagnostics receipt and the
// Admin row. The copy is deliberate: a caller cannot mutate the face by holding
// its state.
func (r *Runtime) State() seam.FaceState {
	if r == nil {
		return seam.FaceState{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.state
	state.Families = append([]string(nil), state.Families...)
	state.Unavailable = append([]string(nil), state.Unavailable...)
	state.Access = state.Access.Clone()
	return state
}

// ID reports the face id this runtime was built for.
func (r *Runtime) ID() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.Face.ID
}

// Close stops the listener. It is safe on a nil Runtime and safe to call twice.
func (r *Runtime) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	wasServing, address := r.state.Serving, r.state.Address
	if r.listening.Stop != nil {
		r.listening.Stop()
	}
	r.server, r.listening = nil, Listening{}
	r.hasServing = false
	r.state.Serving = false
	r.state.Address = ""
	if wasServing {
		// The shutdown counterpart of "tool face ready", and the receipt an
		// operator reads after `--exit-after-seconds`: the exact address that
		// stopped accepting. Without it a clean stop and a leaked listener look
		// identical in the log. Only a face that WAS serving reports one, so a
		// second Close is silent rather than a second receipt.
		r.faceLog().Info("tool face stopped", "receipt", true,
			"address", address, "config_revision", r.cfg.ConfigRevision)
	}
}

func (r *Runtime) faceLog() *slog.Logger {
	return r.log.With(seam.LogKeyModule, string(seam.ModulePalaceToolFace),
		"face", r.state.Label, "face_id", r.state.ID)
}

// cloneFace detaches the slices and maps a FaceConfig carries.
// cloneFace is the boundary every face passes on its way into the runtime. A
// face stored before faces named an agent (2026-11-01) has no role; it serves
// prime, which admits every tool of the face's families, as it did before the
// rule. Refusing it instead put an error on every start of an old profile
// (project lead, 2026-11-10).
func cloneFace(face seam.FaceConfig) seam.FaceConfig {
	face.Families = append([]string(nil), face.Families...)
	face.Access = face.Access.Clone()
	if face.Role == "" {
		face.Role = string(seam.StandingAgentID)
	}
	return face
}

// failureKey identifies one refused attempt: the revision and every field that
// would make the listener different.
func failureKey(face seam.FaceConfig, revision uint64) string {
	return fmt.Sprintf("%d|%s", revision, structureKey(face))
}

// noteFailureLocked remembers a refused attempt (see Runtime.failedKey).
func (r *Runtime) noteFailureLocked(face seam.FaceConfig, revision uint64, err error) {
	r.failedKey, r.failedErr = failureKey(face, revision), err
}
