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
	if ctx == nil {
		ctx = context.Background()
	}
	states := s.attempts.matching(func(st *attemptState) bool {
		b := st.view.Attribution.SelectedBinding
		return b.AccountID == route.AccountID && b.RouteInstanceID == route.RouteInstanceID
	})
	var latest *ProviderRouteAttempt
	for _, st := range states {
		attempt := providerRouteAttempt(st.view, route)
		if attempt == nil {
			continue
		}
		// Wall-clock pick: attempts carry no finish sequence yet (the book is a
		// map and replay drops the log's append order), so a clock step between
		// two replies on one route can pick the older one. Provider readiness
		// orders this against listings by first sight (providerhost/readiness_order.go).
		if latest == nil || attempt.FinishedAt.After(latest.FinishedAt) ||
			(attempt.FinishedAt.Equal(latest.FinishedAt) && attempt.AttemptID > latest.AttemptID) {
			latest = attempt
		}
	}
	decision := "not_found"
	if latest != nil {
		decision = "found"
	}
	s.logRouteReadiness(operationID, route, decision, "none", latest)
	return latest, nil
}

func providerRouteAttempt(v seam.UsageAttemptView, route ProviderRouteAttemptCoordinate) *ProviderRouteAttempt {
	a := v.Attribution
	binding := a.SelectedBinding
	if binding.AccountID != route.AccountID || binding.RouteInstanceID != route.RouteInstanceID ||
		binding.RouteTypeID != route.RouteTypeID || binding.RouteGeneration < 1 ||
		a.CredentialReferenceID != route.CredentialReferenceID ||
		a.CredentialGeneration != route.CredentialGeneration ||
		v.DispatchedAt == nil || v.FinishedAt == nil || a.OperationID == "" {
		return nil
	}
	return &ProviderRouteAttempt{AttemptID: a.AttemptID, OperationID: a.OperationID,
		RouteGeneration: binding.RouteGeneration, FinishedAt: v.FinishedAt.UTC(), Outcome: v.Outcome}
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
