package providerhost

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type CredentialSourcesDiagnostic struct {
	Sources    []seam.DiscoveredCredentialSource `json:"sources,omitempty"`
	ObservedAt string                            `json:"observed_at,omitempty"`
	Observing  bool                              `json:"observing"`
	Error      *seam.HostObservationError        `json:"error,omitempty"`
}

// CredentialSourcesDiagnostic returns the latest actual source observation
// while one owned fresh read runs separately. A stalled source cannot occupy
// the diagnostics lane or prevent queues/startup/errors being read.
func (r *Resources) CredentialSourcesDiagnostic(discovery seam.CredentialDiscovery) CredentialSourcesDiagnostic {
	if r == nil || discovery == nil {
		return CredentialSourcesDiagnostic{Error: &seam.HostObservationError{Reason: "credential_discovery_not_composed"}}
	}
	r.diagnosticMu.Lock()
	defer r.diagnosticMu.Unlock()
	prior := r.diagnosticSources
	if prior.Observing {
		return cloneSourceDiagnostic(prior)
	}
	ctx, finish, err := r.beginPreparation(context.Background())
	if err != nil {
		prior.Error = &seam.HostObservationError{Reason: "resource_owner_closed"}
		return cloneSourceDiagnostic(prior)
	}
	r.diagnosticSources.Observing = true
	go func() {
		defer finish()
		observed, err := discovery.Discover(ctx, seam.CredentialDiscoveryRequest{})
		next := CredentialSourcesDiagnostic{Sources: observed.Sources, ObservedAt: observed.ObservedAt}
		if err != nil {
			var typed seam.TypedError
			if errors.As(err, &typed) {
				cause := typed.UnderlyingCause
				next.Error = &seam.HostObservationError{Code: typed.Code, Message: typed.Message, Cause: &cause}
			} else {
				next.Error = &seam.HostObservationError{CauseType: fmt.Sprintf("%T", err)}
			}
		}
		r.diagnosticMu.Lock()
		if err != nil {
			next.Sources = r.diagnosticSources.Sources
			next.ObservedAt = r.diagnosticSources.ObservedAt
		}
		r.diagnosticSources = next
		r.diagnosticMu.Unlock()
	}()
	return cloneSourceDiagnostic(r.diagnosticSources)
}

func cloneSourceDiagnostic(value CredentialSourcesDiagnostic) CredentialSourcesDiagnostic {
	value.Sources = append([]seam.DiscoveredCredentialSource(nil), value.Sources...)
	if value.Error != nil {
		copy := *value.Error
		value.Error = &copy
	}
	return value
}
