package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/teams"
)

func withTeamsDeliveryProducer(fallback workProducerFactory, host *teams.Host) workProducerFactory {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		if wanted.Kind != "teams.delivery" {
			return fallback(ctx, lifetime, wanted)
		}
		producer, actual, err := host.OpenDeliveryProducer(ctx, lifetime, wanted.ResourceID)
		if err != nil {
			return nil, err
		}
		if actual != wanted {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The Teams delivery producer does not match its retained work."}
		}
		return producer, nil
	}
}
