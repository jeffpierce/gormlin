package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func modelUnavailableRecorder(authority *modeldiscovery.Authority) func(context.Context, seam.OpaqueID, seam.RouteModelCoordinate, int, string) error {
	return func(ctx context.Context, operationID seam.OpaqueID, coordinate seam.RouteModelCoordinate, status int, cause string) error {
		if authority == nil {
			return &modeldiscovery.Error{Cause: "authority_unavailable"}
		}
		return authority.RecordModelUnavailable(ctx, operationID, coordinate, status, cause)
	}
}

func modelAcceptedRecorder(authority *modeldiscovery.Authority) func(context.Context, seam.OpaqueID, seam.RouteModelCoordinate) error {
	return func(ctx context.Context, operationID seam.OpaqueID, coordinate seam.RouteModelCoordinate) error {
		if authority == nil {
			return &modeldiscovery.Error{Cause: "authority_unavailable"}
		}
		return authority.RecordModelAccepted(ctx, operationID, coordinate)
	}
}
