package main

import (
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) readDiagnosticCredentialSources(normal *windowNormal, providers *providerhost.Resources, out map[string]any) []string {
	if normal == nil || normal.deps.CredentialDiscovery == nil {
		out["credential_sources_error"] = map[string]any{"cause": "credential_discovery_not_composed"}
		return nil
	}
	observed := providers.CredentialSourcesDiagnostic(normal.deps.CredentialDiscovery, w.surface.Endpoint.PrincipalID)
	out["credential_sources"], out["credential_sources_observed_at"] = observed.Sources, observed.ObservedAt
	out["credential_sources_observing"], out["credential_sources_error"] = observed.Observing, observed.Error
	var binaries []string
	for _, source := range observed.Sources {
		if source.Kind == seam.CredentialSourceKindCodexExecutable && source.State == seam.CredentialSourceFound && source.Endpoint != "" {
			binaries = append(binaries, source.Endpoint)
		}
	}
	return binaries
}

func diagnosticObservationError(err error) map[string]any {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return map[string]any{"code": typed.Code, "message": typed.Message, "cause": typed.UnderlyingCause}
	}
	return map[string]any{"cause_type": fmt.Sprintf("%T", err)}
}
