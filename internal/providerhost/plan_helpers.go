package providerhost

import (
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func grantsForUses(uses []providerconfig.CredentialUse, routes map[string]providerconfig.Route) []seam.CredentialGrant {
	out := make([]seam.CredentialGrant, 0, len(uses))
	for _, u := range uses {
		r, ok := routes[u.RouteID]
		if !ok {
			continue
		}
		for _, mode := range u.Modes {
			if mode.Valid() {
				out = append(out, seam.CredentialGrant{RouteInstanceID: u.RouteID, RouteTypeID: r.TypeID, Mode: mode, ExpectedCredentialClass: u.ExpectedCredentialClass})
			}
		}
	}
	return out
}
func credentialUse(uses []providerconfig.CredentialUse, routeID string, mode seam.ExecutionMode) (providerconfig.CredentialUse, bool) {
	for _, u := range uses {
		if u.RouteID != routeID {
			continue
		}
		for _, permitted := range u.Modes {
			if permitted == mode {
				u.Modes = []seam.ExecutionMode{mode}
				return u, true
			}
		}
	}
	return providerconfig.CredentialUse{}, false
}
func targetFor(r providerconfig.Route, ref providerconfig.CredentialReference, u providerconfig.CredentialUse) credentialauthority.ResolveTarget {
	return credentialauthority.ResolveTarget{ReferenceID: ref.ID, SourceID: ref.SourceID, AccountID: ref.AccountID, RouteInstanceID: r.ID, RouteTypeID: r.TypeID, Mode: u.Modes[0], ExpectedCredentialClass: u.ExpectedCredentialClass}
}
func metadataKey(t credentialauthority.ResolveTarget) string {
	return t.ReferenceID + "\x00" + t.RouteInstanceID + "\x00" + string(t.Mode)
}
func findMetadata(items []credentialauthority.ActivationMetadata, ref, route string, mode seam.ExecutionMode) (credentialauthority.ActivationMetadata, bool) {
	for _, m := range items {
		if m.Target.ReferenceID == ref && m.Target.RouteInstanceID == route && m.Target.Mode == mode {
			return m, true
		}
	}
	return credentialauthority.ActivationMetadata{}, false
}
func activeRouteModes(desired providerconfig.Desired, generations map[string]int) (map[string]bool, error) {
	projection, err := config.CompileProviderProjection(desired, generations)
	if err != nil {
		return nil, bounded("provider projection", err)
	}
	out := map[string]bool{}
	for _, b := range projection.Bindings {
		out[string(b.Coordinate.RouteInstanceID)+"\x00"+string(b.Coordinate.ExecutionMode)] = true
	}
	for _, route := range desired.Routes {
		if !route.Enabled || route.BillingLaneID == "" || routeBindingCount(desired.Bindings, route.ID) != 0 {
			continue
		}
		for _, mode := range route.Modes {
			out[route.ID+"\x00"+string(mode)] = true
		}
	}
	return out, nil
}

func isCodexRoute(r providerconfig.Route) bool {
	return r.TypeID == providerconfig.RouteTypeOpenAISubscriptionAppServer
}

// Validate only the explicit target path. Each route's factory owns its own
// executable settings; another account may select another executable or fail.
func validateCodexExecutables(_ providerconfig.Desired, requested string) error {
	if requested != "" && !validExecutable(requested) {
		return startupError(seam.CodeConfigInvalid, "codex_executable_invalid", "The selected executable path is invalid.")
	}
	return nil
}
func validExecutable(p string) bool {
	return filepath.IsAbs(p) && p != "" && !strings.ContainsAny(p, "\r\n\x00")
}

// Retained name is a builder compatibility port. Its failures are typed causes,
// isolated by reference preparation; it creates no startup state or repair action.
func hold(message string) error {
	cause := "provider_" + strings.ReplaceAll(strings.ToLower(message), " ", "_")
	return startupError(seam.CodeCredentialUnavailable, cause, "Provider preparation could not complete.")
}
func bounded(op string, err error) error {
	return startupWrap(seam.CodeConfigInvalid, "provider_"+strings.ReplaceAll(op, " ", "_")+"_invalid", err)
}

func routeBindingCount(bindings []providerconfig.Binding, routeID string) int {
	count := 0
	for _, binding := range bindings {
		if binding.RouteID == routeID && binding.Enabled {
			count++
		}
	}
	return count
}
