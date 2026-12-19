package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ProviderRouteAttemptCoordinate struct {
	AccountID             seam.OpaqueID
	RouteInstanceID       seam.OpaqueID
	RouteTypeID           seam.OpaqueID
	RouteGeneration       int
	CredentialReferenceID seam.CredentialReferenceID
	CredentialGeneration  int64
}

type ProviderRouteAttempt struct {
	AttemptID       seam.OpaqueID
	OperationID     seam.OpaqueID
	RouteGeneration int
	FinishedAt      time.Time
	Outcome         string
}

// ReadLatestProviderRouteAttempt returns the latest finished, dispatched
// attempt for one account, route instance/type, and credential generation.
// The observed route generation is retained as provenance, not a lookup key.
func (s *Store) ReadLatestProviderRouteAttempt(ctx context.Context, operationID seam.OpaqueID, route ProviderRouteAttemptCoordinate) (*ProviderRouteAttempt, error) {
	if operationID == "" {
		operationID = seam.NewOpaqueID()
	}
	if s == nil || route.AccountID == "" || route.RouteInstanceID == "" ||
		route.RouteTypeID == "" || route.RouteGeneration < 1 || route.CredentialReferenceID == "" || route.CredentialGeneration < 1 {
		return nil, errors.New("usage: exact provider route coordinate required")
	}
	key := route
	key.RouteGeneration = 0
	s.attempts.mu.RLock()
	last, ok := s.attempts.latestRoute[key]
	s.attempts.mu.RUnlock()
	if !ok {
		s.logRouteReadiness(operationID, route, "not_found", "none", nil)
		return nil, nil
	}
	s.logRouteReadiness(operationID, route, "found", "none", &last)
	return &last, nil
}

// indexRoute runs under the book write lock or during private replay. A
// finished attempt's route and finish time are fixed even on late evidence.
// Keep one scalar result per observed route/credential, never its history.
func (b *book) indexRoute(v *seam.UsageAttemptView) {
	a := &v.Attribution
	binding := &a.SelectedBinding
	if v.DispatchedAt == nil || v.FinishedAt == nil || a.OperationID == "" || binding.RouteGeneration < 1 {
		return
	}
	key := ProviderRouteAttemptCoordinate{AccountID: binding.AccountID, RouteInstanceID: binding.RouteInstanceID,
		RouteTypeID: binding.RouteTypeID, CredentialReferenceID: a.CredentialReferenceID, CredentialGeneration: a.CredentialGeneration}
	finished := v.FinishedAt.UTC()
	last, ok := b.latestRoute[key]
	if !ok || finished.After(last.FinishedAt) || (finished.Equal(last.FinishedAt) && a.AttemptID > last.AttemptID) {
		b.latestRoute[key] = ProviderRouteAttempt{AttemptID: a.AttemptID, OperationID: a.OperationID,
			RouteGeneration: binding.RouteGeneration, FinishedAt: finished, Outcome: v.Outcome}
	}
}

func (s *Store) logRouteReadiness(operationID seam.OpaqueID, route ProviderRouteAttemptCoordinate, decision, cause string, last *ProviderRouteAttempt) {
	if s == nil || s.log == nil {
		return
	}
	lastOperation, lastOutcome := seam.OpaqueID(""), ""
	var lastFinishedAt any = "not_observed"
	var evidenceRouteGeneration any = "not_observed"
	if last != nil {
		lastOperation, lastOutcome = last.OperationID, last.Outcome
		lastFinishedAt = last.FinishedAt.UTC()
		evidenceRouteGeneration = last.RouteGeneration
	}
	s.log.Debug("provider route last-attempt read", "module", "usage", "operation_id", operationID,
		"account_id", route.AccountID, "route_instance_id", route.RouteInstanceID,
		"route_generation", route.RouteGeneration, "credential_reference_id", route.CredentialReferenceID,
		"credential_generation", route.CredentialGeneration, "decision", decision, "cause", cause,
		"evidence_route_generation", evidenceRouteGeneration,
		"last_operation_id", lastOperation, "last_outcome", lastOutcome, "last_finished_at", lastFinishedAt)
}
