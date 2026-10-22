package palace

// bootstrap.go — routing and service entry point for scoped Palace bootstrap.
//
// W-native file, no quarry provenance header (palace-port-manifest.v1.md,
// palace-scoped-bootstrap.v1.md section, row 1): behavioral reference only,
// no lines transplanted. The quarry's resolveRouting/identityOf/Bootstrap read
// through DBManager.GetEngine/ResolveEngine; this file acquires one View per
// named role through ProjectionSource.AcquireView (never AcquireViews, which
// is all-or-nothing — ruling 7), releases every View before returning, and
// stamps each arm with its Generation, reported out as the copied
// {database, digest, sequence} form (ruling 8). The legacy stem derivation
// and the identityOf fallback to the calling agent's identity are dropped:
// the automatic selection r52 forbids both.
//
// contracts/catalog/palace-scoped-bootstrap.v1.md is the authoritative rule
// set for everything in this file.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProfileSource captures the operator's native Palace profile registry at
// operation start, with its exact catalog revision. It is injected rather than
// read from global config so routing remains owned by the native Palace catalog.
// A nil ProfileSource behaves like an install with zero profiles: naming
// "profile" is a hard refusal, never a silent empty match.
type ProfileSource interface {
	PalaceProfiles(ctx context.Context) (ProfileRegistry, uint64, error)
}

// BootstrapService implements seam.PalaceBootstrapService over the projection
// seam and an injected profile source. It owns no bytes, no derived state and
// no receipt (Jeff's Palace ruling 1, Option C).
type BootstrapService struct {
	source   ProjectionSource
	profiles ProfileSource
	log      *slog.Logger
}

var _ seam.PalaceBootstrapService = (*BootstrapService)(nil)

// NewBootstrapService constructs the service. profiles may be nil when no
// profile registry is wired yet; source must not be nil.
func NewBootstrapService(source ProjectionSource, profiles ProfileSource, log *slog.Logger) *BootstrapService {
	if log == nil {
		log = slog.Default()
	}
	return &BootstrapService{source: source, profiles: profiles, log: log}
}

// Bootstrap assembles orientation directly over the projection seam. It reads
// through ProjectionSource.AcquireView only, creates nothing, never writes,
// and never bumps AccessCount or LastAccessed. A cancelled context propagates
// its own error and returns no partial orientation.
func (b *BootstrapService) Bootstrap(ctx context.Context, req seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	started := time.Now()
	if b == nil || b.source == nil {
		return seam.PalaceBootstrapResponse{}, projectionUnavailable("The Palace bootstrap service is unavailable.", CauseProjectionUnavailable)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceBootstrapResponse{}, err
	}

	route, profileRevision, err := b.resolveRoute(ctx, req)
	if err != nil {
		b.diagnostic(req, seam.PalaceBootstrapResponse{}, started, "refused", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	limits, err := resolveBootstrapLimits(req)
	if err != nil {
		b.diagnostic(req, seam.PalaceBootstrapResponse{}, started, "refused", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	names, err := b.source.DatabaseNames(ctx)
	if err != nil {
		b.diagnostic(req, seam.PalaceBootstrapResponse{}, started, "unavailable", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	catalogued := make(map[string]bool, len(names))
	for _, n := range names {
		catalogued[n] = true
	}

	build := &bootstrapBuild{source: b.source, catalogued: catalogued}
	resp := seam.PalaceBootstrapResponse{Profile: req.Profile, ProfileRevision: profileRevision,
		ConfigRevision: profileRevision, Scope: route.toWire(), Complete: true}

	if err := build.addHandoff(ctx, &resp, route.Handoff); err != nil {
		b.diagnostic(req, resp, started, "cancelled", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	arms := []struct {
		role         string
		database     string
		limit        int
		useUpdatedAt bool
		withType     bool
	}{
		{"personal", route.Personal, limits.recent, true, true},
		{"sessions", route.Sessions, limits.session, false, false},
		{"project", route.Project, limits.project, true, true},
		{"shared", route.Shared, limits.context, true, true},
		{"about", route.About, limits.context, true, true},
	}
	for _, arm := range arms {
		if err := build.addStubs(ctx, &resp, arm.role, arm.database, arm.limit, arm.useUpdatedAt, arm.withType); err != nil {
			b.diagnostic(req, resp, started, "cancelled", err.Error())
			return seam.PalaceBootstrapResponse{}, err
		}
	}

	b.diagnostic(req, resp, started, "assembled", "")
	return resp, nil
}

// resolveRoute combines profile and scope into one routing, exactly two ways
// in that compose: a named profile supplies the baseline, an explicit scope
// object overrides individual roles, explicit always wins. Naming neither is
// a hard refusal; there is no derived default (r52).
func (b *BootstrapService) resolveRoute(ctx context.Context, req seam.PalaceBootstrapRequest) (ScopeProfile, uint64, error) {
	explicit := scopeFromWire(req.Scope)
	if err := explicit.validate(); err != nil {
		return ScopeProfile{}, 0, projectionRefused(err.Error(), "bootstrap_scope_invalid")
	}

	var route ScopeProfile
	var profileRevision uint64
	if req.Profile != "" {
		registry, revision, err := b.profileRegistry(ctx)
		if err != nil {
			return ScopeProfile{}, 0, err
		}
		profileRevision = revision
		resolved, err := registry.lookup(req.Profile)
		if err != nil {
			return ScopeProfile{}, 0, projectionRefused(err.Error(), "bootstrap_unknown_profile")
		}
		// A profile that exists but omits Roles keeps its named unresolved refusal.
		// An explicit all-empty Roles object is distinct: it reaches the empty-routing
		// refusal below, which names the profile and asks for a role or explicit scope.
		if resolved.isEmpty() && !resolved.RolesConfigured && explicit.isEmpty() {
			return ScopeProfile{}, 0, ProfileRoleRoutingUnresolved(req.Profile, registry.Names())
		}
		route = resolved
	}
	route = route.overlay(explicit)

	if route.isEmpty() {
		if req.Profile != "" {
			return ScopeProfile{}, 0, projectionRefused("Palace bootstrap profile "+req.Profile+
				" explicitly assigns no role databases. Configure at least one role or supply an explicit scope object.", "bootstrap_routing_required")
		}
		return ScopeProfile{}, 0, projectionRefused("bootstrap requires an explicit \"profile\" or \"scope\"; neither was named. Automatic routing is not derived.", "bootstrap_routing_required")
	}
	if err := route.validate(); err != nil {
		return ScopeProfile{}, 0, projectionRefused(err.Error(), "bootstrap_scope_invalid")
	}
	return route, profileRevision, nil
}

func (b *BootstrapService) profileRegistry(ctx context.Context) (ProfileRegistry, uint64, error) {
	if b.profiles == nil {
		return nil, 0, nil
	}
	registry, revision, err := b.profiles.PalaceProfiles(ctx)
	if err != nil {
		return nil, 0, projectionUnavailable("The Palace profile registry is unavailable.", "bootstrap_profiles_unavailable")
	}
	return registry, revision, nil
}

// bootstrapLimits is the resolved (default-applied, bound-checked) set of
// per-arm limits for one call.
type bootstrapLimits struct {
	session, project, recent, context int
}

// resolveBootstrapLimits applies the contract's defaults and bound: each
// limit is 0..25, refusing rather than truncating silently. A nil pointer
// means "not supplied" and takes the stated default; an explicit 0 is a
// distinct, valid request for zero entries from that arm.
func resolveBootstrapLimits(req seam.PalaceBootstrapRequest) (bootstrapLimits, error) {
	session, err := resolveBootstrapLimit(req.SessionLimit, seam.PalaceBootstrapDefaultSessionLimit)
	if err != nil {
		return bootstrapLimits{}, err
	}
	project, err := resolveBootstrapLimit(req.ProjectLimit, seam.PalaceBootstrapDefaultProjectLimit)
	if err != nil {
		return bootstrapLimits{}, err
	}
	recent, err := resolveBootstrapLimit(req.RecentLimit, seam.PalaceBootstrapDefaultRecentLimit)
	if err != nil {
		return bootstrapLimits{}, err
	}
	contextLimit, err := resolveBootstrapLimit(req.ContextLimit, seam.PalaceBootstrapDefaultContextLimit)
	if err != nil {
		return bootstrapLimits{}, err
	}
	return bootstrapLimits{session: session, project: project, recent: recent, context: contextLimit}, nil
}

func resolveBootstrapLimit(v *int, def int) (int, error) {
	if v == nil {
		return def, nil
	}
	if *v < 0 || *v > seam.PalaceBootstrapMaxRoleLimit {
		return 0, projectionRefused(fmt.Sprintf("the requested limit %d is out of range 0..%d", *v, seam.PalaceBootstrapMaxRoleLimit), "bootstrap_limit_out_of_range")
	}
	return *v, nil
}

// diagnostic logs module palace, operation palace_bootstrap: profile,
// resolved role/database/generation per arm, config revision, per-arm
// returned counts, handoff returned/total bytes, duration, outcome and
// cause. No subject, content, handoff body or credential material appears.
// operation_id is not threaded here: no ctx-carried operation id exists
// anywhere else in this package either (projectionDiagnostic and
// memoryDiagnostic are the same), so none is invented for this leaf alone.
func (b *BootstrapService) diagnostic(req seam.PalaceBootstrapRequest, resp seam.PalaceBootstrapResponse, started time.Time, outcome, cause string) {
	if b == nil || b.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "palace_bootstrap",
		"profile", req.Profile, "profile_revision", resp.ProfileRevision,
		"recent_count", len(resp.Recent), "sessions_count", len(resp.Sessions),
		"project_count", len(resp.Project), "shared_count", len(resp.Shared),
		"about_count", len(resp.About),
		"duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	if resp.Handoff != nil {
		args = append(args, "handoff_returned_bytes", resp.Handoff.Range.ReturnedBytes, "handoff_total_bytes", resp.Handoff.Range.TotalBytes)
	}
	for _, role := range resp.Roles {
		args = append(args, "role_"+role.Role+"_database", role.Database, "role_"+role.Role+"_available", role.Available)
		if role.Provenance != nil {
			args = append(args, "role_"+role.Role+"_sequence", role.Provenance.Sequence, "role_"+role.Role+"_digest", projectionDigestPrefix(role.Provenance.Digest))
		}
	}
	if outcome == "refused" || outcome == "unavailable" || outcome == "cancelled" {
		b.log.Warn("palace bootstrap", args...)
		return
	}
	b.log.Info("palace bootstrap", args...)
}
