package modeldiscovery

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// start records the attempt before any provider is contacted, so a reader sees
// an unfinished attempt (refresh_interrupted or in progress) beside the last
// success. The returned sequence orders flights on one scope.
func (a *Authority) start(_ context.Context, o Observation) (int64, error) {
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := scopeKey(o)
	sc := m.bindingScopes()[key]
	if sc == nil {
		sc = &bindingScope{binding: o.Binding}
		m.binding[key] = sc
	}
	sc.seq = m.next()
	o.Models = nil
	sc.latest = clone(&o)
	return sc.seq, nil
}

// finish completes the attempt it started. A flight that a newer attempt on
// the same scope has replaced is dropped: it may not displace newer inventory.
func (a *Authority) finish(_ context.Context, sequence int64, o Observation, models []byte) error {
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	sc := m.bindingScopes()[scopeKey(o)]
	if sc == nil {
		return &Error{Cause: "observation_missing"}
	}
	if sc.seq != sequence {
		a.log.Info("model discovery result superseded", "module", string(seam.ModuleModelDiscovery), "observation_id", o.ID, "outcome", o.Outcome, "latest_sequence", sc.seq, "sequence", sequence)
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
