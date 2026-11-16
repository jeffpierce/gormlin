package usage

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// errPolicyQueryPeriod refuses a summary of a period no ceiling repeats on.
var errPolicyQueryPeriod = errors.New("a ceiling summary period must be day, week or month")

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

// PolicySummary reads occupancy and policy evidence in one bounded
// snapshot.
func (s *Store) PolicySummary(ctx context.Context, q seam.RequestPolicyQuery) (seam.RequestPolicySummary, error) {
	now := time.Now().UTC()
	if !seam.ValidCeilingPeriod(q.Period) {
		return seam.RequestPolicySummary{RequestPolicyQuery: q, AsOf: now}, errPolicyQueryPeriod
	}
	q = q.InPeriod(now)
	out := seam.RequestPolicySummary{RequestPolicyQuery: q, AsOf: now, Completeness: "complete"}
	if err := validPolicyQuery(q); err != nil {
		return out, err
	}
	counts := s.countOccupancy(q.Scope, q.WindowStart, q.WindowEnd)
	out.Occupied = counts.occupied
	out.PossibleEffect = counts.possibleEffect
	out.Reserved = counts.reserved
	out.Held = counts.held
	out.Released = counts.released
	// A read changes nothing, and the alerts badge polls it every two seconds
	// while a ceiling is enabled; admission logs its own receipt.
	s.log.Debug("usage: policy summary read", "module", "usage", "account_id", q.Scope.AccountID, "route_instance_id", q.Scope.RouteInstanceID, "model_binding_id", q.Scope.ModelBindingID, "vendor_model_id", q.Scope.VendorModelID, "execution_mode", q.Scope.ExecutionMode, "billing_lane_id", q.Scope.BillingLaneID, "window_start", q.WindowStart, "window_end", q.WindowEnd, "period", q.Period, "occupied", out.Occupied, "possible_effect", out.PossibleEffect, "reserved", out.Reserved, "held", out.Held, "released", out.Released, "completeness", out.Completeness)
	return out, nil
}

var _ seam.RequestPolicyReader = (*Store)(nil)
