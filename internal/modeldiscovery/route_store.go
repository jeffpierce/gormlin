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
	sequence := m.next()
	sc.seq, sc.listingSeq = sequence, sequence
	o.Models = nil
	sc.latest = clone(&o)
	return sequence, nil
}

func (a *Authority) finishRoute(_ context.Context, sequence int64, o *RouteObservation, models []byte) error {
	m := &a.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	sc := m.routeScopes()[routeScopeKey(o.Route, o.ConfigurationRevision)]
	if sc == nil {
		return &Error{Cause: "observation_missing"}
	}
	if sc.listingSeq != sequence {
		a.log.Info("route model discovery result superseded", "module", string(seam.ModuleModelDiscovery),
			"observation_id", o.ID, "outcome", o.Outcome, "latest_sequence", sc.seq,
			"listing_sequence", sc.listingSeq, "sequence", sequence)
		return &Error{Cause: "listing_superseded"}
	}
	var inventory []seam.ProviderModel
	if o.Outcome == Success {
		if err := json.Unmarshal(models, &inventory); err != nil {
			return &Error{Cause: "stored_inventory_invalid"}
		}
		if err := applyModelAvailabilityMarks(&inventory, sc.marks, o.Route, o.ConfigurationRevision, o.CredentialGeneration); err != nil {
			return err
		}
		encoded, err := validateModels(seam.ProviderModelList{Models: inventory, ProviderRequestID: o.ProviderRequestID})
		if err != nil || json.Unmarshal(encoded, &inventory) != nil {
			return &Error{Cause: "stored_inventory_invalid"}
		}
		if inventory == nil {
			inventory = []seam.ProviderModel{}
		}
		o.Models, o.ModelCount = inventory, len(inventory)
	}
	if sc.seq == sequence {
		latest := clone(*o)
		latest.Models = nil
		sc.latest = &latest
	}
	if o.Outcome == Success {
		sc.success, sc.successSeq = clone(o), sequence
		a.inventory.WakeAll()
	}
	return nil
}
