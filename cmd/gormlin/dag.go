package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) dagProducerFactory(store *dag.Store) func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		var producer *conversation.WorkProducer
		var identity seam.WorkProducerIdentity
		var err error
		switch wanted.Kind {
		case conversation.MessageWorkProducerKind:
			producer, identity, _, err = w.store.OpenMessageWorkProducer(ctx, lifetime, wanted.ResourceID)
		case "dag.run":
			producer, identity, err = store.OpenWorkProducer(ctx, lifetime, wanted.ResourceID)
		default:
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "This work producer kind is not registered."}
		}
		if err != nil {
			return nil, err
		}
		if identity != wanted {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The saved work producer does not match its owning resource."}
		}
		return producer, nil
	}
}
