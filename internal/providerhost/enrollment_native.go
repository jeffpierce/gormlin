package providerhost

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// enrollmentNativeInstallation keeps the durable installation locator separate
// from the executable selected for this process. The locator survives updater
// version changes; the resolved path is captured by the route preparation.
func (a *EnrollmentAdmin) enrollmentNativeInstallation(ctx context.Context, route enrollmentRoute, request seam.ProviderEnrollment) (providerconfig.NativeInstallation, string, error) {
	if !route.native {
		return providerconfig.NativeInstallation{}, "", nil
	}
	selection := providerconfig.NativeInstallation{}
	provenance := "requested"
	candidates := 0
	requested := strings.TrimSpace(request.NativeExecutable)
	installationPath := strings.TrimSpace(request.NativeInstallationPath)
	if installationPath != "" {
		selection = providerconfig.CodexInstallationForPath(installationPath)
	} else if requested != "" {
		selection = providerconfig.CodexInstallationForPath(requested)
	} else {
		var ok bool
		var err error
		selection, _, ok, err = configuredCodexInstallation(ctx, a.config)
		if err != nil {
			return selection, "", a.nativeEnrollmentRefusal(request, "codex_installation_unavailable", "configured-route", 0)
		}
		if ok {
			provenance = string(seam.ProvenanceConfiguredRoute)
		} else if a.config == nil && a.resources != nil && strings.TrimSpace(a.resources.NativeExecutable()) != "" {
			selection = providerconfig.CodexInstallationForPath(a.resources.NativeExecutable())
			provenance = "legacy-resource"
		} else {
			search := locateCodexExecutable(a.log, string(request.CommandID))
			candidates = search.Candidates
			if search.Path == "" || !search.Completed {
				return selection, "", a.nativeEnrollmentRefusal(request, "enrollment_process_unavailable", string(seam.ProvenanceKnownLocation), candidates)
			}
			selection = search.Installation
			if selection.Kind == "" {
				selection = providerconfig.CodexInstallationForPath(search.Path)
			}
			provenance = string(seam.ProvenanceKnownLocation)
		}
	}
	if err := selection.Validate(); err != nil {
		return selection, "", a.nativeEnrollmentRefusal(request, "enrollment_process_unavailable", provenance, candidates)
	}
	resolved := resolveCodexInstallation(selection, a.log, string(request.CommandID))
	if resolved.Path == "" {
		return selection, "", a.nativeEnrollmentRefusal(request, "enrollment_process_unavailable", provenance, candidates)
	}
	a.log.Info("native enrollment installation selected", "module", "providerhost", "receipt", true,
		"command_id", request.CommandID, "route_instance_id", request.RouteInstanceID,
		"expected_revision", request.ExpectedRevision, "installation_kind", selection.Kind,
		"installation_path", selection.Path, "provenance", provenance, "candidates", candidates,
		"executable", resolved.Path)
	return selection, resolved.Path, nil
}

// enrollmentNativeExecutable remains as a narrow compatibility helper for
// existing in-package callers. New route writes use the locator plus resolved
// executable returned by enrollmentNativeInstallation.
func (a *EnrollmentAdmin) enrollmentNativeExecutable(route enrollmentRoute, request seam.ProviderEnrollment) (string, error) {
	_, executable, err := a.enrollmentNativeInstallation(context.Background(), route, request)
	return executable, err
}

func (a *EnrollmentAdmin) nativeEnrollmentRefusal(request seam.ProviderEnrollment, cause, provenance string, candidates int) error {
	a.log.Warn("native enrollment installation refused", "module", "providerhost", "receipt", true,
		"command_id", request.CommandID, "route_instance_id", request.RouteInstanceID,
		"expected_revision", request.ExpectedRevision, "executable", request.NativeExecutable,
		"provenance", provenance, "candidates", candidates, "cause_type", cause)
	return enrollmentError(seam.CodeRouteUnavailable, cause)
}
