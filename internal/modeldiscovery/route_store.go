package modeldiscovery

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) startRoute(_ context.Context, o RouteObservation) (int64, error) {
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := routeScopeKey(o.Route, o.ConfigurationRevision)
	sc := m.routeScopes()[key]
	if sc == nil {
		sc = &routeScope{route: o.Route, revision: o.ConfigurationRevision}
		m.route[key] = sc
	}
	sc.seq = m.next()
	o.Models = nil
	sc.latest = clone(&o)
	return sc.seq, nil
}

func (a *Authority) finishRoute(_ context.Context, sequence int64, o RouteObservation, models []byte) error {
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	sc := m.routeScopes()[routeScopeKey(o.Route, o.ConfigurationRevision)]
	if sc == nil {
		return &Error{Cause: "observation_missing"}
	}
	if sc.seq != sequence {
		a.log.Info("route model discovery result superseded", "module", string(seam.ModuleModelDiscovery), "observation_id", o.ID, "outcome", o.Outcome, "latest_sequence", sc.seq, "sequence", sequence)
		return nil
	}
	var inventory []seam.ProviderModel
	if o.Outcome == Success {
		if err := json.Unmarshal(models, &inventory); err != nil {
			return &Error{Cause: "stored_inventory_invalid"}
		}
	}
	o.Models = nil
	sc.latest = clone(&o)
	if o.Outcome == Success {
		success := clone(&o)
		success.Models = inventory
		if success.Models == nil {
			success.Models = []seam.ProviderModel{}
		}
		sc.success, sc.successSeq = success, sequence
	}
	return nil
}
