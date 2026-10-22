package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/heartbeatruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *windowStartup) composeHeartbeats(ctx context.Context, d windowDeps, activity seam.AgentActivityReader) (*heartbeatruntime.Service, error) {
	return heartbeatruntime.New(ctx, heartbeatruntime.Config{
		Ledger: d.ledger, Store: heartbeat.NewStore(d.ledger, w.log), Conversations: w.store,
		Configuration: d.configAuthority, Endpoint: w.surface.Endpoint, Lifetime: w.ctx, Logger: w.log,
		Activity: activity,
	})
}

func withHeartbeatProducer(fallback workProducerFactory, host *heartbeatruntime.Service) workProducerFactory {
	return func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		if wanted.Kind != "heartbeat.occurrence" {
			return fallback(ctx, lifetime, wanted)
		}
		return host.OpenProducerIdentity(ctx, lifetime, wanted)
	}
}
