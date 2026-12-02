package palace

// bootstrap_resolve.go — resolve-only half of Bootstrap, for the Palace face
// access gate.
//
// A bootstrap request names a profile and/or a partial scope; the databases it
// reads are only known after the profile registry and the scope overlay have
// been combined. The palace_bootstrap family must authorize READ on all six
// resolved role databases BEFORE any of them is touched, so this method runs
// the SAME resolveRoute Bootstrap runs and stops there: it acquires no View,
// reads no arm and writes nothing. Face authorization uses PrepareBootstrap
// below, which captures the complete route and its revision for execution.
//
// Gormlin-native; nothing ported.

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveBootstrapScope returns the six resolved role databases for req, with
// the same refusals Bootstrap gives for naming neither profile nor scope, an
// unknown profile, a profile without role routing, or an invalid database name.
func (b *BootstrapService) ResolveBootstrapScope(ctx context.Context, req seam.PalaceBootstrapRequest) (seam.PalaceBootstrapScope, error) {
	if b == nil || b.source == nil {
		return seam.PalaceBootstrapScope{}, projectionUnavailable("The Palace bootstrap service is unavailable.", CauseProjectionUnavailable)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceBootstrapScope{}, err
	}
	route, _, err := b.resolveRoute(ctx, req)
	if err != nil {
		return seam.PalaceBootstrapScope{}, err
	}
	return route.toWire(), nil
}

// PrepareBootstrap captures the exact role routing and profile revision before
// face authorization. The returned function closes over values, not caller-owned
// pointers, and performs no further profile lookup. It must be invoked only after
// the caller has authorized the separately returned scope.
func (b *BootstrapService) PrepareBootstrap(ctx context.Context, req seam.PalaceBootstrapRequest, personalFallback string, allowUnknownProfileFallback bool, excludedPersonal string) (seam.PalaceBootstrapScope, func(context.Context) (seam.PalaceBootstrapResponse, error), error) {
	started := time.Now()
	operationID := string(seam.NewOpaqueID())
	fallbackNote := ""
	// The fallback receipt is written only once the caller's gate has authorized
	// and invoked the prepared function, so "bootstrap continues" is never logged
	// for a request the gate then denies.
	var fallbackReceipt func()
	if b == nil || b.source == nil {
		return seam.PalaceBootstrapScope{}, nil, projectionUnavailable("The Palace bootstrap service is unavailable.", CauseProjectionUnavailable)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceBootstrapScope{}, nil, err
	}
	route, revision, err := b.resolveRoute(ctx, req)
	if err != nil {
		if !allowUnknownProfileFallback || personalFallback == "" || !unknownBootstrapProfile(err) {
			b.diagnostic(operationID, req, seam.PalaceBootstrapResponse{}, started, "refused", err.Error())
			return seam.PalaceBootstrapScope{}, nil, err
		}
		registry, currentRevision, registryErr := b.profileRegistry(ctx)
		if registryErr != nil {
			return seam.PalaceBootstrapScope{}, nil, registryErr
		}
		revision = currentRevision
		route = (ScopeProfile{Personal: personalFallback}).overlay(scopeFromWire(req.Scope))
		if err := route.validate(); err != nil {
			return seam.PalaceBootstrapScope{}, nil, projectionRefused(err.Error(), "bootstrap_scope_invalid")
		}
		route, revision = b.fillSetupAbout(ctx, route, registry, revision)
		fallbackNote = "unknown profile " + req.Profile + "; used personal and about"
		requestedProfile, personalDB, aboutDB := req.Profile, route.Personal, route.About
		fallbackReceipt = func() {
			b.log.Info("palace bootstrap unknown profile; using personal and setup about roles",
				"module", "palace", "operation_id", operationID, "decision_point", "bootstrap_profile_fallback",
				"requested_profile", requestedProfile, "cause_type", "bootstrap_unknown_profile",
				"personal_database", personalDB, "about_database", aboutDB, "effect", "bootstrap continues", "receipt", true)
		}
		req.Profile = ""
	}
	if route.Personal == "" && personalFallback != "" {
		route.Personal = personalFallback
		if err := route.validate(); err != nil {
			return seam.PalaceBootstrapScope{}, nil, projectionRefused(err.Error(), "bootstrap_scope_invalid")
		}
	}
	// A caller that failed to provision its exact intended personal database
	// may omit that role while retaining the captured revision and other roles.
	if excludedPersonal != "" && route.Personal == excludedPersonal {
		route.Personal = ""
	}
	// Copy the pointer-valued limits before yielding to the gate.
	req = copyBootstrapRequest(req)
	return route.toWire(), func(callCtx context.Context) (seam.PalaceBootstrapResponse, error) {
		if err := memoryContext(callCtx); err != nil {
			b.diagnostic(operationID, req, seam.PalaceBootstrapResponse{}, started, "cancelled", err.Error())
			return seam.PalaceBootstrapResponse{}, err
		}
		if fallbackReceipt != nil {
			fallbackReceipt()
		}
		response, err := b.bootstrapResolved(callCtx, req, route, revision, started, operationID)
		if err == nil {
			response.ProfileFallback = fallbackNote
		}
		return response, err
	}, nil
}

func unknownBootstrapProfile(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.UnderlyingCause.Type == "bootstrap_unknown_profile"
}

func copyBootstrapRequest(req seam.PalaceBootstrapRequest) seam.PalaceBootstrapRequest {
	if req.Scope != nil {
		scope := *req.Scope
		req.Scope = &scope
	}
	copyLimit := func(v *int) *int {
		if v == nil {
			return nil
		}
		n := *v
		return &n
	}
	req.SessionLimit = copyLimit(req.SessionLimit)
	req.ProjectLimit = copyLimit(req.ProjectLimit)
	req.RecentLimit = copyLimit(req.RecentLimit)
	req.ContextLimit = copyLimit(req.ContextLimit)
	return req
}
