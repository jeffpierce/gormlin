package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) validateWorkSelectionTx(ctx context.Context, _ *ledger.WriteTx, revision uint64, binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate) error {
	if route == nil {
		if s.workBindingValidator == nil {
			return configAdmissionError("binding_validator_missing", "The work binding authority is not configured.")
		}
		return s.workBindingValidator(ctx, nil, revision, binding)
	}
	if binding != (seam.WorkBindingIntent{}) || s.workRouteModelValidator == nil {
		return configAdmissionError("route_model_validator_missing", "The work route and model authority is not configured.")
	}
	return s.workRouteModelValidator(ctx, nil, revision, *route)
}

func (s *Store) validateWorkDispatchSelectionTx(ctx context.Context, _ *ledger.WriteTx, revision uint64, binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate, accepted seam.Accepted) error {
	if route == nil {
		if s.workDispatchValidator == nil {
			return configAdmissionError("dispatch_validator_missing", "Work dispatch qualification is unavailable.")
		}
		return s.workDispatchValidator(ctx, nil, revision, binding, accepted)
	}
	if binding != (seam.WorkBindingIntent{}) || s.workRouteModelDispatchValidator == nil {
		return configAdmissionError("route_model_dispatch_validator_missing", "Work route and model dispatch qualification is unavailable.")
	}
	return s.workRouteModelDispatchValidator(ctx, nil, revision, *route, accepted)
}

func workSelectionMode(origin dispatchOrigin) seam.ExecutionMode {
	if origin.routeModel != nil {
		return origin.routeModel.ExecutionMode
	}
	return origin.binding.ExecutionMode
}

func workRouteIntent(route *seam.RouteModelCoordinate) *seam.RouteModelIntent {
	if route == nil {
		return nil
	}
	choice := route.RouteModelIntent
	return &choice
}

func validWorkRouteSelection(r seam.RouteModelIntent) bool {
	return r.AccountID != "" && r.RouteInstanceID != "" && r.RouteTypeID != "" &&
		r.BillingLaneID != "" && r.VendorModelID != "" && r.ExecutionMode.Valid()
}
