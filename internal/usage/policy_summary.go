package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validPolicyQuery(q seam.RequestPolicyQuery) error {
	scope := q.Scope
	legacy := scope.ModelBindingID != "" && scope.VendorModelID == "" && scope.ExecutionMode == ""
	routeModel := scope.ModelBindingID == "" && scope.VendorModelID != "" && scope.ExecutionMode.Valid()
	if scope.AccountID == "" || scope.RouteInstanceID == "" || scope.BillingLaneID == "" || scope.IntendedClass == "" || (!legacy && !routeModel) {
		return errors.New("request policy summary requires either an exact legacy binding or a route/model/mode, plus account, route, billing lane and intended class")
	}
	if q.WindowStart.IsZero() || q.WindowEnd.IsZero() || !q.WindowStart.Before(q.WindowEnd) {
		return errors.New("request policy summary requires a positive UTC window")
	}
	return nil
}

// PolicySummary reads occupancy and policy evidence in one bounded ledger
// snapshot. Historical rows with no trustworthy admission boundary leave the
// summary explicitly unknown rather than being treated as zero.
func (s *Store) PolicySummary(ctx context.Context, q seam.RequestPolicyQuery) (seam.RequestPolicySummary, error) {
	now := time.Now().UTC()
	out := seam.RequestPolicySummary{RequestPolicyQuery: q, AsOf: now, Completeness: "complete"}
	if err := validPolicyQuery(q); err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	counts, err := s.countOccupancy(ctx, tx, q.Scope, q.WindowStart, q.WindowEnd)
	if err != nil {
		return out, err
	}
	out.Occupied = counts.occupied
	out.PossibleEffect = counts.possibleEffect
	out.Reserved = counts.reserved
	out.Held = counts.held
	out.Released = counts.released
	if counts.unknown {
		out.Completeness = "unknown"
		out.Reason = "historical_admission_boundary_unknown"
	}
	s.log.Info("usage: policy summary read", "module", "usage", "receipt", true, "account_id", q.Scope.AccountID, "route_instance_id", q.Scope.RouteInstanceID, "model_binding_id", q.Scope.ModelBindingID, "vendor_model_id", q.Scope.VendorModelID, "execution_mode", q.Scope.ExecutionMode, "billing_lane_id", q.Scope.BillingLaneID, "window_start", q.WindowStart, "window_end", q.WindowEnd, "occupied", out.Occupied, "possible_effect", out.PossibleEffect, "reserved", out.Reserved, "held", out.Held, "released", out.Released, "completeness", out.Completeness)
	return out, nil
}

var _ seam.RequestPolicyReader = (*Store)(nil)
