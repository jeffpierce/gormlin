package main

// palace_bootstrap.go — Gormlin-native; nothing ported. The composition root's one
// construction of the scoped Palace bootstrap service
// (the scoped bootstrap contract), shared by the windowed path
// (window_normal_palace.go) and the headless path (headless.go), the same rule
// palace_recall.go, palace_crosslink.go, palace_maintenance.go,
// palace_similarity.go, palace_backup.go and palace_citations.go follow.
//
// The service is reached through the palace_bootstrap agent tool, the tool face
// (toolface.FamilyDeps.Bootstrap) and context compaction (context_compaction.go).
// The bridge query gormlin.palace.bootstrap.v1 serves the Admin Memory Bank
// orientation panel through this same service.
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
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolspalacebootstrap "github.com/jeffpierce/gormlin/internal/tools/palacebootstrap"
)

// palaceBootstrapWiring is the orientation half of one open Palace store. A zero
// value is a valid unwired state — no Palace store, therefore no orientation — and
// the field is nil-safe at every consumer: the tool family is reported unavailable
// at bring-up, never an orientation with every arm empty.
//
// service is held as the seam INTERFACE rather than the concrete *BootstrapService
// NewBootstrapService returns, so a zero value can never become a non-nil interface
// holding a nil pointer at a tool-face family mount.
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
		out.releaseProfiles = bindPalaceProfiles(palace, authority, log)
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
	//   - there is no recall arm and no mailbox arm, so an orientation is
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
		"routing", "profile-baseline-plus-explicit-role-overrides-plus-setup-about", "recall_arm", false, "mailbox_arm", false,
		"writes", false, "handoff_max_bytes", seam.PalaceBootstrapMaxHandoffBytes,
		"profile_alone_routes", routedProfiles > 0,
		"profile_alone_cause", seam.PalaceProfileRoleRoutingUnresolved)
	return out
}

// bindPalaceProfiles imports the saved palace.profiles list into a native catalog
// that has no profile registry yet, then makes that registry the configuration's
// profile view and the target of later profile edits. Even an unavailable
// registry stays bound: settings remain readable and correcting or retrying a
// saved list can initialize this exact owner live, without a restart.
func bindPalaceProfiles(palace *palacestore.Store, authority *config.Authority, log *slog.Logger) func() {
	// A new profile's about role is written before the catalog's first write.
	setupAboutRole(context.Background(), palace, authority, log)
	initial := authority.PalaceProfilesConfigInput()
	migrated, initErr := palace.InitializePalaceProfiles(context.Background(), initial)
	if _, _, ready, readErr := palace.ReadPalaceProfiles(context.Background()); readErr != nil || !ready {
		cause := errors.Join(initErr, readErr)
		if cause == nil {
			cause = errors.New("Palace native profile catalog is not initialized")
		}
		log.Warn("Palace profile catalog not initialized", "effect", "palace_profile_routing_unavailable_until_settings_repaired",
			"module", string(seam.ModulePalace), "cause_type", "native_profile_catalog_initialize_failed",
			"profiles", len(initial), "cause_type_detail", fmt.Sprintf("%T", cause))
	}
	if migrated {
		log.Info("Palace profile catalog migrated", "module", string(seam.ModulePalace),
			"receipt", true, "profiles", len(initial), "source", "configuration-projection")
	}
	projection := func(ctx context.Context) ([]seam.PalaceProfile, uint64, error) {
		profiles, revision, ready, err := palace.ReadPalaceProfiles(ctx)
		if err != nil {
			return nil, 0, err
		}
		if !ready {
			return nil, 0, config.ErrPalaceProfilesUninitialized
		}
		return profiles, revision, nil
	}
	writer := func(ctx context.Context, profiles []seam.PalaceProfile) error {
		_, err := palace.ReplacePalaceProfiles(ctx, profiles)
		return err
	}
	initialize := func(ctx context.Context, profiles []seam.PalaceProfile) error {
		_, err := palace.InitializePalaceProfiles(ctx, profiles)
		return err
	}
	retry := func(ctx context.Context, profiles []seam.PalaceProfile, revision uint64, ready bool) error {
		_, err := palace.RetryPalaceProfiles(ctx, profiles, revision, ready)
		return err
	}
	release, err := authority.BindPalaceProfiles(projection, writer, config.PalaceProfilesRecovery{Initialize: initialize, Retry: retry})
	if err != nil {
		log.Warn("Palace profile configuration projection unavailable", "effect", "palace_profile_settings_not_synced", "module", string(seam.ModulePalace),
			"cause_type", "native_profile_projection_install_failed", "cause", err.Error())
		return nil
	}
	return release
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

// bootstrapService is the dependency of the palace_bootstrap family, the tool face
// and context compaction, or nil when no Palace store was opened.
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
