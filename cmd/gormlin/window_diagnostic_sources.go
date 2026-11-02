package main

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// readDiagnosticCredentialSources fills the credential-source fields of the
// components section and returns the Codex executables those sources found.
func (w *windowStartup) readDiagnosticCredentialSources(normal *windowNormal, providers *providerhost.Resources, out *seam.HostComponentsDiagnostics) []string {
	if normal == nil || normal.deps.CredentialDiscovery == nil {
		out.CredentialSourcesError = &seam.HostObservationError{Reason: "credential_discovery_not_composed"}
		return nil
	}
	observed := providers.CredentialSourcesDiagnostic(normal.deps.CredentialDiscovery)
	out.CredentialSources, out.CredentialSourcesObserved = observed.Sources, observed.ObservedAt
	out.CredentialSourcesObserving, out.CredentialSourcesError = observed.Observing, observed.Error
	var binaries []string
	for _, source := range observed.Sources {
		if source.Kind == seam.CredentialSourceKindCodexExecutable && source.State == seam.CredentialSourceFound && source.Endpoint != "" {
			binaries = append(binaries, source.Endpoint)
		}
	}
	return binaries
}

func diagnosticObservationError(err error) seam.HostObservationError {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause := typed.UnderlyingCause
		return seam.HostObservationError{Code: typed.Code, Message: typed.Message, Cause: &cause}
	}
	return seam.HostObservationError{CauseType: fmt.Sprintf("%T", err)}
}
