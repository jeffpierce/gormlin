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
	Error      map[string]any                    `json:"error,omitempty"`
}

// CredentialSourcesDiagnostic returns the latest actual source observation
// while one owned fresh read runs separately. A stalled source cannot occupy
// the diagnostics lane or prevent queues/startup/errors being read.
func (r *Resources) CredentialSourcesDiagnostic(discovery seam.CredentialDiscovery, principal seam.OpaqueID) CredentialSourcesDiagnostic {
	if r == nil || discovery == nil {
		return CredentialSourcesDiagnostic{Error: map[string]any{"cause": "credential_discovery_not_composed"}}
	}
	r.diagnosticMu.Lock()
	defer r.diagnosticMu.Unlock()
	prior := r.diagnosticSources
	if prior.Observing {
		return cloneSourceDiagnostic(prior)
	}
	ctx, finish, err := r.beginPreparation(context.Background())
	if err != nil {
		prior.Error = map[string]any{"cause": "resource_owner_closed"}
		return cloneSourceDiagnostic(prior)
	}
	r.diagnosticSources.Observing = true
	go func() {
		defer finish()
		observed, err := discovery.Discover(ctx, seam.CredentialDiscoveryRequest{PrincipalID: principal})
		next := CredentialSourcesDiagnostic{Sources: observed.Sources, ObservedAt: observed.ObservedAt}
		if err != nil {
			var typed seam.TypedError
			if errors.As(err, &typed) {
				next.Error = map[string]any{"code": typed.Code, "message": typed.Message, "cause": typed.UnderlyingCause}
			} else {
				next.Error = map[string]any{"cause_type": fmt.Sprintf("%T", err)}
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
		copy := map[string]any{}
		for key, field := range value.Error {
			copy[key] = field
		}
		value.Error = copy
	}
	return value
}
