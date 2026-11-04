package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/heartbeatruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) composeHeartbeats(ctx context.Context, d windowDeps, activity seam.AgentActivityReader) (*heartbeatruntime.Service, *heartbeat.Store, error) {
	store := heartbeat.NewStore(d.homes, w.log)
	service, err := heartbeatruntime.New(ctx, heartbeatruntime.Config{
		Homes: d.homes, Store: store, Conversations: w.store,
		Configuration: d.configAuthority, Endpoint: w.surface.Endpoint, Lifetime: w.ctx, Logger: w.log,
		Activity: activity,
	})
	return service, store, err
}

func withHeartbeatProducer(fallback workProducerFactory, host *heartbeatruntime.Service) workProducerFactory {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		if wanted.Kind != "heartbeat.occurrence" {
			return fallback(ctx, lifetime, wanted)
		}
		return host.OpenProducerIdentity(ctx, lifetime, wanted)
	}
}
