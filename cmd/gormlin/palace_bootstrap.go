package main

// palace_bootstrap.go — W-native; no quarry provenance. The composition root's one
// construction of the scoped Palace bootstrap service
// (contracts/catalog/palace-scoped-bootstrap.v1.md), shared by the windowed path
// (window_normal_palace.go) and the headless path (headless.go), the same rule
// palace_recall.go, palace_crosslink.go, palace_maintenance.go,
// palace_similarity.go, palace_backup.go and palace_citations.go follow.
//
// It closes the gap docs/claude-code-palace-2f-result-2026-09-22.md records as the
// palace-scoped-bootstrap verdict, verbatim: "Leaf service sound in isolation (8/8
// unit tests) but totally unexposed: no tool, no bridge route, no `palace.profiles`
// config field, no composition-root caller, no frontend consumer, 0/6 witness
// legs." The `palace.profiles` field landed on 2026-09-22
// (internal/config/palace_profiles.go); this file is the caller, and the two
// remaining items on that list are the tool family and the bridge route it feeds.
//
// ★ TWO DEPENDENCIES, AND THE SECOND ONE IS WHY THIS FILE EXISTS AT ALL.
// The Store owns the live profile registry beside its database catalog. The
// configuration authority remains the existing edit/reference surface: startup
// migrates its saved list once when an older native catalog has no registry, and
// later config edits project into the native catalog through its ordered consumer.
// Bootstrap reads the Store on each call.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebootstrap "github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
)

// palaceBootstrapWiring is the orientation half of one open Palace store. A zero
// value is a valid unwired state — no Palace store, therefore no orientation — and
// the field is nil-safe at every consumer: the bridge route refuses
// capability-not-wired and the tool family is reported unavailable at bring-up,
// never an orientation with every arm empty.
//
// service is held as the seam INTERFACE rather than the concrete *BootstrapService
// NewBootstrapService returns, so a zero value can never become a non-nil interface
// holding a nil pointer at a bridge Deps literal or a tool-face family mount.
type palaceBootstrapWiring struct {
	service seam.PalaceBootstrapService
	// profilesWired reports whether this native catalog has an initialized
	// profile registry, distinct from the Store-backed bootstrap service.
	profilesWired   bool
	releaseProfiles func()
}

// composePalaceBootstrap builds the service over one open Palace store and binds
// the existing configuration surface when available. With no config authority,
// an already-initialized native registry still routes profiles; a legacy uninitialized
// catalog remains explicitly unavailable.
//
// A nil store yields the zero value: a host with no configured Palace directory is
// a real state, and reporting it is better than constructing a service over
// nothing.
func composePalaceBootstrap(palace *palacestore.Store, authority *config.Authority,
	log *slog.Logger) palaceBootstrapWiring {
	if palace == nil {
		return palaceBootstrapWiring{}
	}
	if log == nil {
		log = slog.Default()
	}
	out := palaceBootstrapWiring{}
	if authority != nil {
		initial := authority.PalaceProfilesConfigInput()
		migrated, err := palace.InitializePalaceProfiles(context.Background(), initial)
		if err != nil {
			log.Warn("Palace profile catalog migration unavailable", "effect", "palace_profiles_not_migrated", "module", string(seam.ModulePalace),
				"cause_type", "native_profile_catalog_initialize_failed", "cause", err.Error())
		} else if migrated {
			log.Info("Palace profile catalog migrated", "module", string(seam.ModulePalace),
				"receipt", true, "profiles", len(initial), "source", "configuration-projection")
		}
		projection := func(ctx context.Context) ([]seam.PalaceProfile, uint64, error) {
			profiles, revision, ready, err := palace.ReadPalaceProfiles(ctx)
			if err != nil {
				return nil, 0, err
			}
			if !ready {
				return nil, 0, errors.New("Palace native profile catalog is not initialized")
			}
			return profiles, revision, nil
		}
		writer := func(ctx context.Context, profiles []seam.PalaceProfile) error {
			_, err := palace.ReplacePalaceProfiles(ctx, profiles)
			return err
		}
		release, err := authority.BindPalaceProfiles(projection, writer)
		if err != nil {
			log.Warn("Palace profile configuration projection unavailable", "effect", "palace_profile_settings_not_synced", "module", string(seam.ModulePalace),
				"cause_type", "native_profile_projection_install_failed", "cause", err.Error())
		} else {
			out.releaseProfiles = release
		}
	}
	if _, _, ready, err := palace.ReadPalaceProfiles(context.Background()); err == nil {
		out.profilesWired = ready
	}
	out.service = palacestore.NewBootstrapService(palace, palace, log)
	// The receipt an operator reads to know this host can orient a session, over which
	// roles, and what an orientation will NOT do — without reading source. Four facts
	// beside the wiring flag are the ones that decide how a call must be written and
	// how its answer must be read:
	//
	//   - routing is explicit only, so a call naming neither profile nor scope refuses;
	//   - there is no recall arm (ruling 25) and no mailbox arm, so an orientation is
	//     not a search and not a message check;
	//   - nothing is written, not even an access counter;
	//   - a profile with six-role data routes on its stored roles; a legacy profile
	//     without that data keeps the named unresolved refusal.
	routedProfiles, unresolvedProfiles := nativeProfileRoutingCounts(palace)
	log.Info("palace bootstrap receipt", "module", string(seam.ModulePalace), "receipt", true,
		"stage", "bootstrap-wiring", "bootstrap_wired", out.service != nil,
		"tool_family", toolspalacebootstrap.FamilyName, "actions", "bootstrap",
		"roles", "personal,shared,about,project,sessions,handoff",
		"profiles_wired", out.profilesWired, "profiles_configured", nativeProfileCount(palace),
		"profiles_with_role_routing", routedProfiles, "profiles_without_role_routing", unresolvedProfiles,
		"profile_source", "native_palace_catalog",
		"routing", "profile-baseline-plus-explicit-role-overrides", "recall_arm", false, "mailbox_arm", false,
		"writes", false, "handoff_max_bytes", seam.PalaceBootstrapMaxHandoffBytes,
		"profile_alone_routes", routedProfiles > 0,
		"profile_alone_cause", seam.PalaceProfileRoleRoutingUnresolved)
	return out
}

func nativeProfileRoutingCounts(palace *palacestore.Store) (routed, unresolved int) {
	profiles, _, ready, err := palace.ReadPalaceProfiles(context.Background())
	if err != nil || !ready {
		return -1, -1
	}
	for _, profile := range profiles {
		if profile.Roles == nil {
			unresolved++
			continue
		}
		if profile.Roles.Personal != "" || profile.Roles.Shared != "" || profile.Roles.About != "" ||
			profile.Roles.Project != "" || profile.Roles.Sessions != "" || profile.Roles.Handoff != "" {
			routed++
		} else {
			unresolved++
		}
	}
	return routed, unresolved
}

func nativeProfileCount(palace *palacestore.Store) int {
	profiles, _, ready, err := palace.ReadPalaceProfiles(context.Background())
	if err != nil || !ready {
		return -1
	}
	return len(profiles)
}

// bootstrapService is the palace_bootstrap family's and the bridge route's
// dependency, or nil when no Palace store was opened.
func (w palaceBootstrapWiring) bootstrapService() seam.PalaceBootstrapService {
	if w.service == nil {
		return nil
	}
	return w.service
}

func (w palaceBootstrapWiring) close() {
	if w.releaseProfiles != nil {
		w.releaseProfiles()
	}
}

// registerBootstrapTool mounts the palace_bootstrap agent tool on one registry.
// The contract's Consumer sentence names "the agent tool palace_bootstrap, the
// bridge query gormlin.palace.bootstrap.v1, the Admin Memory Bank orientation
// panel, and the loopback HTTP/MCP face with its origin allowlist"; this call and
// the route beside it are the first two.
//
// It lives here beside the one construction of the service for the same reason
// registerRecallTool lives in palace_recall.go, and it reports the same two facts
// separately: a service existing and a registration having happened. A nil registry
// registers nothing and is not a failure — the headless path has no agent registry
// and reaches the same family through toolface.FamilyDeps.Bootstrap, which is the
// path the contract's own witness plan runs on.
func (w palaceBootstrapWiring) registerBootstrapTool(registry *tools.Registry, log *slog.Logger) bool {
	if log == nil {
		log = slog.Default()
	}
	service := w.bootstrapService()
	registered := registry != nil && service != nil
	if registered {
		toolspalacebootstrap.Register(registry, service)
	}
	log.Info("palace bootstrap receipt", "module", string(seam.ModulePalace), "receipt", true,
		"stage", "bootstrap-agent-tool", "tool_family", toolspalacebootstrap.FamilyName,
		"registered", registered, "service_wired", service != nil, "agent_registry", registry != nil)
	return registered
}
