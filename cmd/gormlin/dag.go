package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) dagProducerFactory(store *dag.Store) func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		switch wanted.Kind {
		case conversation.MessageWorkProducerKind:
			producer, _, _, err := w.store.OpenMessageWorkProducer(ctx, lifetime, wanted.ResourceID)
			return producer, err
		case seam.DAGRunWorkProducerKind:
			producer, _, err := store.OpenWorkProducer(ctx, lifetime, wanted.ResourceID)
			return producer, err
		default:
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "This work producer kind is not registered."}
		}
	}
}
