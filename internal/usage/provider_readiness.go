package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	if s == nil || s.ledger == nil || route.AccountID == "" || route.RouteInstanceID == "" ||
		route.RouteTypeID == "" || route.RouteGeneration < 1 || route.CredentialReferenceID == "" || route.CredentialGeneration < 1 {
		return nil, errors.New("usage: exact provider route coordinate required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		s.logRouteReadiness(operationID, route, "read_failed", "ledger_read_failed", nil)
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT attempt_id,projection_json FROM usage_attempts
		WHERE account_id=? AND route_instance_id=? ORDER BY admitted_ns DESC,attempt_id DESC`,
		string(route.AccountID), string(route.RouteInstanceID))
	if err != nil {
		s.logRouteReadiness(operationID, route, "read_failed", "route_attempt_query_failed", nil)
		return nil, err
	}
	defer rows.Close()
	var latest *ProviderRouteAttempt
	for rows.Next() {
		var attemptID, raw string
		if err := rows.Scan(&attemptID, &raw); err != nil {
			s.logRouteReadiness(operationID, route, "read_failed", "route_attempt_scan_failed", nil)
			return nil, err
		}
		attempt, err := decodeProviderRouteAttempt(attemptID, raw, route)
		if err != nil {
			s.logRouteReadiness(operationID, route, "read_failed", "route_attempt_projection_invalid", nil)
			return nil, err
		}
		if attempt == nil {
			continue
		}
		if latest == nil || attempt.FinishedAt.After(latest.FinishedAt) ||
			(attempt.FinishedAt.Equal(latest.FinishedAt) && attempt.AttemptID > latest.AttemptID) {
			latest = attempt
		}
	}
	if err := rows.Err(); err != nil {
		s.logRouteReadiness(operationID, route, "read_failed", "route_attempt_iteration_failed", nil)
		return nil, err
	}
	decision := "not_found"
	if latest != nil {
		decision = "found"
	}
	s.logRouteReadiness(operationID, route, decision, "none", latest)
	return latest, nil
}

func decodeProviderRouteAttempt(attemptID, raw string, route ProviderRouteAttemptCoordinate) (*ProviderRouteAttempt, error) {
	var projection struct {
		Attribution struct {
			OperationID           seam.OpaqueID              `json:"operation_id"`
			CredentialReferenceID seam.CredentialReferenceID `json:"credential_reference_id"`
			CredentialGeneration  int64                      `json:"credential_generation"`
			SelectedBinding       struct {
				AccountID       seam.OpaqueID `json:"account_id"`
				RouteInstanceID seam.OpaqueID `json:"route_instance_id"`
				RouteTypeID     seam.OpaqueID `json:"route_type_id"`
				RouteGeneration int           `json:"route_generation"`
			} `json:"selected_binding"`
		} `json:"attribution"`
		DispatchedAt *time.Time `json:"dispatched_at"`
		FinishedAt   *time.Time `json:"finished_at"`
		Outcome      string     `json:"outcome"`
	}
	if err := json.Unmarshal([]byte(raw), &projection); err != nil {
		return nil, fmt.Errorf("usage: provider attempt projection decode failed")
	}
	binding := projection.Attribution.SelectedBinding
	if binding.AccountID != route.AccountID || binding.RouteInstanceID != route.RouteInstanceID ||
		binding.RouteTypeID != route.RouteTypeID || binding.RouteGeneration < 1 ||
		projection.Attribution.CredentialReferenceID != route.CredentialReferenceID ||
		projection.Attribution.CredentialGeneration != route.CredentialGeneration ||
		projection.DispatchedAt == nil || projection.FinishedAt == nil || projection.Attribution.OperationID == "" {
		return nil, nil
	}
	return &ProviderRouteAttempt{AttemptID: seam.OpaqueID(attemptID), OperationID: projection.Attribution.OperationID,
		RouteGeneration: binding.RouteGeneration,
		FinishedAt:      projection.FinishedAt.UTC(), Outcome: projection.Outcome}, nil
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
