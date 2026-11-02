package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) composeDAGStore(d windowDeps, workerWaiting func(seam.OpaqueID, string) bool, resolveWorkspace dag.WorkspaceResolver) (*dag.Store, func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error), error) {
	store, err := dag.NewStore(dag.StoreConfig{Homes: d.homes, Conversations: w.store, Configuration: d.configAuthority, Lifetime: w.ctx, Logger: w.log, WorkerWaiting: workerWaiting, Objects: w.objects, ResolveWorkspace: resolveWorkspace, Pools: composeRoutePools(d, w.log)})
	if err != nil {
		return nil, nil, err
	}
	factory := func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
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
	return store, factory, nil
}
