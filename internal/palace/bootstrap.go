package palace

// bootstrap.go — routing and service entry point for scoped Palace bootstrap.
//
// Gormlin-native file, no provenance header: behavioral reference only,
// no lines transplanted. The earlier resolveRouting/identityOf/Bootstrap read
// through DBManager.GetEngine/ResolveEngine; this file acquires one View per
// named role through ProjectionSource.AcquireView (never AcquireViews, which
// is all-or-nothing), releases every View before returning, and
// stamps each arm with its Generation, reported out as the copied
// {database, digest, sequence} form. The legacy stem derivation
// and the identityOf fallback to the calling agent's identity are dropped:
// automatic selection is forbidden.

import (
	"context"
	"errors"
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
// no receipt.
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
	operationID := string(seam.NewOpaqueID())
	if b == nil || b.source == nil {
		return seam.PalaceBootstrapResponse{}, projectionUnavailable("The Palace bootstrap service is unavailable.", CauseProjectionUnavailable)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceBootstrapResponse{}, err
	}

	route, profileRevision, err := b.resolveRoute(ctx, req)
	if err != nil {
		b.diagnostic(operationID, req, seam.PalaceBootstrapResponse{}, started, "refused", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	return b.bootstrapResolved(ctx, req, route, profileRevision, started, operationID)
}

// bootstrapResolved uses an already captured route. In particular, an empty
// role stays empty even if the registry changes while a face authorizes it.
func (b *BootstrapService) bootstrapResolved(ctx context.Context, req seam.PalaceBootstrapRequest, route ScopeProfile, profileRevision uint64, started time.Time, operationID string) (seam.PalaceBootstrapResponse, error) {
	limits, err := resolveBootstrapLimits(req)
	if err != nil {
		b.diagnostic(operationID, req, seam.PalaceBootstrapResponse{}, started, "refused", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	if len(limits.adjusted) > 0 {
		b.log.Info("palace bootstrap limit clamped", "module", "palace", "operation_id", operationID,
			"decision_point", "bootstrap_limit", "adjustments", limits.adjusted,
			"cause", "bootstrap_limit_out_of_range", "effect", "bootstrap continues", "receipt", true)
	}
	names, err := b.source.DatabaseNames(ctx)
	if err != nil {
		b.diagnostic(operationID, req, seam.PalaceBootstrapResponse{}, started, "unavailable", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	catalogued := make(map[string]bool, len(names))
	for _, n := range names {
		catalogued[n] = true
	}

	build := &bootstrapBuild{source: b.source, catalogued: catalogued, log: b.log, operationID: operationID}
	resp := seam.PalaceBootstrapResponse{Profile: req.Profile, ProfileRevision: profileRevision,
		ConfigRevision: profileRevision, Scope: route.toWire(), Complete: true,
		LimitAdjustments: limits.responseAdjustments}

	if err := build.addHandoff(ctx, &resp, route.Handoff); err != nil {
		b.diagnostic(operationID, req, resp, started, "cancelled", err.Error())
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
			b.diagnostic(operationID, req, resp, started, "cancelled", err.Error())
			return seam.PalaceBootstrapResponse{}, err
		}
	}

	if err := memoryContext(ctx); err != nil {
		b.diagnostic(operationID, req, resp, started, "cancelled", err.Error())
		return seam.PalaceBootstrapResponse{}, err
	}
	b.diagnostic(operationID, req, resp, started, "assembled", "")
	return resp, nil
}

// resolveRoute combines profile and scope into one routing, exactly two ways
// in that compose: a named profile supplies the baseline, an explicit scope
// object overrides individual roles, explicit always wins. Naming neither is
// a hard refusal; there is no derived default. The one install-wide route is
// the about role a new profile's setup writes (fillSetupAbout).
func (b *BootstrapService) resolveRoute(ctx context.Context, req seam.PalaceBootstrapRequest) (ScopeProfile, uint64, error) {
	explicit := scopeFromWire(req.Scope)
	if err := explicit.validate(); err != nil {
		return ScopeProfile{}, 0, projectionRefused(err.Error(), "bootstrap_scope_invalid")
	}

	var route ScopeProfile
	var registry ProfileRegistry
	var profileRevision uint64
	if req.Profile != "" {
		var err error
		registry, profileRevision, err = b.profileRegistry(ctx)
		if err != nil {
			return ScopeProfile{}, 0, err
		}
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
	route, profileRevision = b.fillSetupAbout(ctx, route, registry, profileRevision)
	return route, profileRevision, nil
}

func (b *BootstrapService) profileRegistry(ctx context.Context) (ProfileRegistry, uint64, error) {
	if b.profiles == nil {
		return nil, 0, nil
	}
	registry, revision, err := b.profiles.PalaceProfiles(ctx)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, err
		}
		return nil, 0, projectionUnavailable("The Palace profile registry is unavailable.", "bootstrap_profiles_unavailable")
	}
	return registry, revision, nil
}

// bootstrapLimits is the resolved (default-applied, bound-checked) set of
// per-arm limits for one call.
type bootstrapLimits struct {
	session, project, recent, context int
	adjusted                          []string
	responseAdjustments               []seam.PalaceLimitAdjustment
}

// resolveBootstrapLimits applies the contract's defaults and bound: each
// limit is 0..25, clamping outliers. A nil pointer
// means "not supplied" and takes the stated default; an explicit 0 is a
// distinct, valid request for zero entries from that arm.
func resolveBootstrapLimits(req seam.PalaceBootstrapRequest) (bootstrapLimits, error) {
	limits := bootstrapLimits{}
	var err error
	limits.session, err = resolveBootstrapLimit(req.SessionLimit, seam.PalaceBootstrapDefaultSessionLimit, "session", &limits.adjusted, &limits.responseAdjustments)
	if err != nil {
		return limits, err
	}
	limits.project, err = resolveBootstrapLimit(req.ProjectLimit, seam.PalaceBootstrapDefaultProjectLimit, "project", &limits.adjusted, &limits.responseAdjustments)
	if err != nil {
		return limits, err
	}
	limits.recent, err = resolveBootstrapLimit(req.RecentLimit, seam.PalaceBootstrapDefaultRecentLimit, "recent", &limits.adjusted, &limits.responseAdjustments)
	if err != nil {
		return limits, err
	}
	limits.context, err = resolveBootstrapLimit(req.ContextLimit, seam.PalaceBootstrapDefaultContextLimit, "context", &limits.adjusted, &limits.responseAdjustments)
	if err != nil {
		return limits, err
	}
	return limits, nil
}

func resolveBootstrapLimit(v *int, def int, role string, adjusted *[]string, responseAdjustments *[]seam.PalaceLimitAdjustment) (int, error) {
	if v == nil {
		return def, nil
	}
	clamped := *v
	if clamped < 0 {
		clamped = 0
	} else if clamped > seam.PalaceBootstrapMaxRoleLimit {
		clamped = seam.PalaceBootstrapMaxRoleLimit
	}
	if clamped != *v {
		*adjusted = append(*adjusted, fmt.Sprintf("%s:%d->%d", role, *v, clamped))
		*responseAdjustments = append(*responseAdjustments, seam.PalaceLimitAdjustment{Parameter: role, Requested: *v, Applied: clamped})
	}
	return clamped, nil
}

// diagnostic logs module palace, operation palace_bootstrap: profile,
// resolved role/database/generation per arm, config revision, per-arm
// returned counts, handoff returned/total bytes, duration, outcome and
// cause. No subject, content, handoff body or credential material appears.
func (b *BootstrapService) diagnostic(operationID string, req seam.PalaceBootstrapRequest, resp seam.PalaceBootstrapResponse, started time.Time, outcome, cause string) {
	if b == nil || b.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "palace_bootstrap",
		"operation_id", operationID, "profile", req.Profile, "profile_revision", resp.ProfileRevision,
		"role_personal_database", resp.Scope.Personal, "role_shared_database", resp.Scope.Shared,
		"role_about_database", resp.Scope.About, "role_project_database", resp.Scope.Project,
		"role_sessions_database", resp.Scope.Sessions, "role_handoff_database", resp.Scope.Handoff,
		"recent_count", len(resp.Recent), "sessions_count", len(resp.Sessions),
		"project_count", len(resp.Project), "shared_count", len(resp.Shared),
		"about_count", len(resp.About),
		"duration_ms", time.Since(started).Milliseconds(),
		"outcome", outcome, "cause", cause}
	if resp.Handoff != nil {
		args = append(args, "handoff_returned_bytes", resp.Handoff.Range.ReturnedBytes, "handoff_total_bytes", resp.Handoff.Range.TotalBytes)
	}
	for _, role := range resp.Roles {
		args = append(args, "role_"+role.Role+"_available", role.Available)
		if role.Provenance != nil {
			args = append(args, "role_"+role.Role+"_sequence", role.Provenance.Sequence, "role_"+role.Role+"_digest", projectionDigestPrefix(role.Provenance.Digest))
		}
	}
	logOutcome(b.log, outcome, "palace bootstrap", args...)
}
