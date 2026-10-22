package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func newMessageAuthority(p *profile, intent seam.WorkBindingIntent, coord seam.BindingCoordinate, live bool) (*message.Authority, error) {
	metadata, err := config.BindingMetadata(p.snapshot.Config, coord)
	if err != nil {
		return nil, err
	}
	u := usage.NewStore(p.ledger, p.log)
	u.SetDispatchGuard(conversation.GuardDispatchEffectTx)
	u.RequirePolicy()
	var runtime *providerruntime.Registry
	var recovery seam.ManagedRecoveryResolver
	if live {
		runtime, recovery = p.resources.Runtime, p.resources.ManagedRecovery
	}
	a := message.New(message.Config{Runtime: runtime, ManagedRecovery: recovery, Store: p.store, Journal: p.store, UsageStore: u, UsageMetadata: map[seam.OpaqueID]seam.UsageBindingMetadata{coord.ModelBindingID: metadata}, Catalog: message.Catalog{coord.ModelBindingID: coord}, Classifier: classifier{}, ReadConfigRevision: func(ctx context.Context) (seam.ConfigRevision, error) {
		s, e := p.authority.Read(ctx)
		if e != nil {
			return seam.ConfigRevision{}, e
		}
		return seam.ConfigRevisionInt(int64(s.Revision)), nil
	}, Logger: p.log})
	return a, nil
}
