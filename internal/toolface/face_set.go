// Gormlin-native; nothing ported.
//
// face_set.go runs the LIST of Palace faces. Every entry in palace_tool_faces is its own Runtime with its own
// listener, policy, access gate and writer stamp, keyed by the face's stable id.
// One face failing to bind does not stop its siblings: it reports its own
// FaceState.Cause, and the others keep serving.
//
// A live edit reconciles the desired list against the running one by id:
// a new id starts just that face, a missing id stops just that face, and a
// present id is handed its new configuration (Runtime.Apply decides between an
// access-only swap and a rebind). The set owns no durable bytes.
package toolface

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetConfig is what every face in the set shares. The per-face parts (listen,
// families, hook, access) come from each FaceConfig.
type SetConfig struct {
	// Deps carries the Palace services. Every face mounts its own registry over
	// the same services; the gate on each call is what scopes them.
	Deps FamilyDeps
	// ReadPermissionTier reads the live operator mode for every face call.
	ReadPermissionTier PermissionTierReader
	// HookFactory builds a hook handler for a face that enables the hook.
	HookFactory func() http.Handler
	// RoleTools resolves each face's role to its admitted tools; RoleRevision
	// is the cheap read each face's role watch makes when RoleChanges is raised
	// (RuntimeConfig).
	RoleTools    RoleToolsFunc
	RoleRevision RoleRevisionFunc
	RoleChanges  RoleChangesFunc
	// Permissions is the late-bound toolperm authority for every face; nil
	// leaves face calls to the tier and policy (the headless path).
	Permissions *FacePermissions
	// Name, Version and Instructions populate each initialize response.
	Name, Version, Instructions string
	// SpillDir receives over-budget results. Empty disables spilling.
	SpillDir string
	// Log receives every face's records. Nil uses slog.Default().
	Log *slog.Logger
}

// FaceSet is the running list of faces.
type FaceSet struct {
	mu    sync.Mutex
	cfg   SetConfig
	log   *slog.Logger
	faces map[string]*Runtime
	// order is the desired list's id order, so States reads like the config.
	order []string
	// refused holds an entry that could not become a Runtime at all (no id, or
	// a duplicate id), so Admin still shows it with its cause.
	refused []seam.FaceState
	// closed is set by Close; a closed set starts no face from a later list.
	closed bool
	// onClose holds the releases Close runs once, after the faces stop.
	onClose []func()
}

// StartSet brings up every enabled face in the list. It returns a FaceSet in
// every case; err joins each face's own failure and is nil only when every
// enabled face is serving.
func StartSet(cfg SetConfig, faces []seam.FaceConfig, revision uint64, source string) (*FaceSet, error) {
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	s := &FaceSet{cfg: cfg, log: log, faces: map[string]*Runtime{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s, s.reconcileLocked(faces, revision, source)
}

// Apply reconciles the running faces with the desired list. Unchanged faces are
// untouched. The returned error joins each face's own refusal, each named by id.
// A closed set applies nothing: a list delivered after Close starts no listener.
func (s *FaceSet) Apply(faces []seam.FaceConfig, revision uint64, source string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.log.Debug("tool face list ignored: the face set is closed", seam.LogKeyModule, string(seam.ModulePalaceToolFace),
			"config_revision", revision, "source", source, "requested_faces", len(faces))
		return nil
	}
	return s.reconcileLocked(faces, revision, source)
}

// OnClose registers release to run once when the set closes, after its faces
// stop. The composition root passes the set's configuration subscription here,
// so the subscription ends with the set it drives. On a closed set release runs
// at once.
func (s *FaceSet) OnClose(release func()) {
	if s == nil || release == nil {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.onClose = append(s.onClose, release)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	release()
}

func (s *FaceSet) reconcileLocked(faces []seam.FaceConfig, revision uint64, source string) error {
	var errs []error
	desired := make(map[string]bool, len(faces))
	order := make([]string, 0, len(faces))
	refused := make([]seam.FaceState, 0)
	listens := map[string]string{} // enabled listen address -> face id

	s.retireRemovedLocked(faces, revision)

	for _, face := range faces {
		face = cloneFace(face)
		id := face.ID
		if id == "" || id != strings.TrimSpace(id) {
			err := fmt.Errorf("a tool face entry has no usable id (%q); every face needs a stable id", id)
			s.logRefused(id, revision, err)
			refused = append(refused, refusedState(face, revision, source, err))
			errs = append(errs, err)
			continue
		}
		if desired[id] {
			err := fmt.Errorf("tool face id %q appears twice; the later entry was ignored", id)
			s.logRefused(id, revision, err)
			refused = append(refused, refusedState(face, revision, source, err))
			errs = append(errs, err)
			continue
		}
		desired[id] = true
		order = append(order, id)

		if face.Enabled {
			if other, clash := listens[face.ListenAddress()]; clash && !strings.HasSuffix(face.ListenAddress(), ":0") {
				err := fmt.Errorf("tool face %q wants %s, which face %q already uses", id, face.ListenAddress(), other)
				s.logRefused(id, revision, err)
				refused = append(refused, refusedState(face, revision, source, err))
				errs = append(errs, err)
				// A face that is already running stays exactly as it is; the clash is
				// reported beside it. A new one is never started.
				if _, running := s.faces[id]; !running {
					delete(desired, id)
					order = order[:len(order)-1]
				}
				continue
			}
			listens[face.ListenAddress()] = id
		}

		if existing, ok := s.faces[id]; ok {
			if err := existing.Apply(face, revision, source); err != nil {
				errs = append(errs, fmt.Errorf("tool face %q: %w", id, err))
			}
			continue
		}
		runtime, err := Start(RuntimeConfig{
			Face: face, ConfigRevision: revision, Source: source, Deps: s.cfg.Deps,
			ReadPermissionTier: s.cfg.ReadPermissionTier, RoleTools: s.cfg.RoleTools, RoleRevision: s.cfg.RoleRevision,
			RoleChanges: s.cfg.RoleChanges, Permissions: s.cfg.Permissions,
			HookFactory: s.cfg.HookFactory, Name: s.cfg.Name, Version: s.cfg.Version,
			Instructions: s.cfg.Instructions, SpillDir: s.cfg.SpillDir, Log: s.log,
		})
		s.faces[id] = runtime
		s.log.Info("tool face added", seam.LogKeyModule, string(seam.ModulePalaceToolFace),
			"receipt", true, "face_id", id, "enabled", face.Enabled, "config_revision", revision)
		if err != nil {
			errs = append(errs, fmt.Errorf("tool face %q: %w", id, err))
		}
	}

	// A face the desired list no longer names is stopped; only that face.
	for id, runtime := range s.faces {
		if desired[id] {
			continue
		}
		address := runtime.State().Address
		runtime.Close()
		delete(s.faces, id)
		s.log.Info("tool face removed", seam.LogKeyModule, string(seam.ModulePalaceToolFace),
			"receipt", true, "face_id", id, "address", address, "config_revision", revision)
	}
	s.order, s.refused = order, refused
	return errors.Join(errs...)
}

func (s *FaceSet) logRefused(id string, revision uint64, err error) {
	s.log.Warn("tool face entry refused", "effect", "face_not_started", seam.LogKeyModule, string(seam.ModulePalaceToolFace),
		"receipt", true, "face_id", id, "config_revision", revision, "cause", err.Error())
}

// refusedState is the state of an entry that never became a Runtime.
func refusedState(face seam.FaceConfig, revision uint64, source string, err error) seam.FaceState {
	return seam.FaceState{Configured: face.Enabled, ID: face.ID, Label: face.Identity(),
		Access: face.Access.Clone(), Listen: face.ListenAddress(), Families: face.Families,
		HookEnabled: face.HookEnabled, ConfigRevision: revision, Source: source, Cause: err.Error()}
}

// States returns every face's observable state in the desired list's order,
// then any entry that was refused outright. Each carries its own ID and ACTIVE
// access.
func (s *FaceSet) States() []seam.FaceState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	states := make([]seam.FaceState, 0, len(s.order)+len(s.refused))
	for _, id := range s.order {
		if runtime := s.faces[id]; runtime != nil {
			states = append(states, runtime.State())
		}
	}
	return append(states, s.refused...)
}

// Face returns one face's runtime by id, or nil.
func (s *FaceSet) Face(id string) *Runtime {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.faces[id]
}

// Close stops every face, refuses every later list, and then runs the releases
// registered with OnClose. Safe on a nil set and safe to call twice.
func (s *FaceSet) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closed = true
	for id, runtime := range s.faces {
		runtime.Close()
		delete(s.faces, id)
	}
	s.order, s.refused = nil, nil
	releases := s.onClose
	s.onClose = nil
	s.mu.Unlock()
	// Outside the lock: a release may take its owner's lock (the configuration
	// authority's unsubscribe does).
	for _, release := range releases {
		release()
	}
}
