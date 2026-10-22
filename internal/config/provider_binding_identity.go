package config

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// bindingIdentity is the immutable part of identity-coordinates.v1. Route
// generation is intentionally absent: a replacement generation preserves the
// same binding coordinate.
type bindingIdentity struct {
	AccountID     string
	RouteID       string
	RouteTypeID   string
	VendorModelID string
	Mode          seam.ExecutionMode
	BillingLaneID string
}

type bindingHistoryReader interface {
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func (a *Authority) validateBindingIdentityHistory(ctx context.Context, candidate Config) error {
	tx, err := a.ledger.BeginRead(ctx)
	if err != nil {
		return configError(seam.CodePolicyUnavailable, "binding_history_unavailable", "Provider binding identity history is unavailable.")
	}
	defer tx.Close()
	return validateBindingIdentityHistoryTx(ctx, tx, candidate)
}

// validateBindingIdentityHistoryTx checks only IDs present in candidate. A
// contradictory historical ID that is not being used by this mutation does
// not block unrelated provider changes; an ID used by the candidate is held
// conservatively when its history cannot be resolved to one tuple.
func validateBindingIdentityHistoryTx(ctx context.Context, q bindingHistoryReader, candidate Config) error {
	want, err := bindingIdentities(candidate)
	if err != nil || len(want) == 0 {
		return err
	}
	rows, err := q.Query(ctx, "SELECT snapshot_json FROM configuration_revisions ORDER BY revision")
	if err != nil {
		return configError(seam.CodePolicyUnavailable, "binding_history_unavailable", "Provider binding identity history is unavailable.")
	}
	defer rows.Close()
	have := make(map[string]bindingIdentity, len(want))
	ambiguous := make(map[string]bool)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return configError(seam.CodePolicyUnavailable, "binding_history_unavailable", "Provider binding identity history is unreadable.")
		}
		var snapshot Config
		if err := json.Unmarshal([]byte(raw), &snapshot); err != nil {
			return configError(seam.CodePolicyUnavailable, "binding_history_invalid", "A saved provider binding identity snapshot is unreadable.")
		}
		past, err := bindingIdentitiesFiltered(snapshot, want)
		if err != nil {
			return err
		}
		for id, identity := range past {
			if _, interested := want[id]; !interested {
				continue
			}
			if prior, exists := have[id]; exists && prior != identity {
				// A legacy selection hold may have persisted the coordinate with
				// no model yet. That placeholder is not a binding assignment:
				// retain a later explicit model, but never let a later placeholder
				// erase an already-bound model.
				if sameStableCoordinate(prior, identity) {
					if bindingIdentityHistoryConflict(prior, identity) {
						ambiguous[id] = true
						continue
					}
					have[id] = mergeBindingIdentity(prior, identity)
					continue
				}
				ambiguous[id] = true
				continue
			}
			have[id] = identity
		}
	}
	if err := rows.Err(); err != nil {
		return configError(seam.CodePolicyUnavailable, "binding_history_unavailable", "Provider binding identity history could not be read.")
	}
	return compareBindingIdentityHistory(want, have, ambiguous)
}

func compareBindingIdentityHistory(want, have map[string]bindingIdentity, ambiguous map[string]bool) error {
	for id, identity := range want {
		if ambiguous[id] {
			return bindingIdentityConflict(id, "model binding identity history is contradictory")
		}
		if prior, exists := have[id]; exists && !bindingIdentityCompatible(prior, identity) {
			return bindingIdentityConflict(id, "model binding ID is assigned to a different provider coordinate")
		}
	}
	return nil
}

func bindingIdentityHistoryConflict(a, b bindingIdentity) bool {
	return (a.VendorModelID != "" && b.VendorModelID != "" && a.VendorModelID != b.VendorModelID) ||
		(a.BillingLaneID != "" && b.BillingLaneID != "" && a.BillingLaneID != b.BillingLaneID)
}

func sameStableCoordinate(a, b bindingIdentity) bool {
	return a.AccountID == b.AccountID && a.RouteID == b.RouteID && a.RouteTypeID == b.RouteTypeID && a.Mode == b.Mode
}

func bindingIdentityCompatible(prior, candidate bindingIdentity) bool {
	if !sameStableCoordinate(prior, candidate) {
		return false
	}
	if prior.VendorModelID != "" && prior.VendorModelID != candidate.VendorModelID {
		return false
	}
	if prior.BillingLaneID != "" && prior.BillingLaneID != candidate.BillingLaneID {
		return false
	}
	return true
}

func mergeBindingIdentity(a, b bindingIdentity) bindingIdentity {
	if a.VendorModelID == "" {
		a.VendorModelID = b.VendorModelID
	}
	if a.BillingLaneID == "" {
		a.BillingLaneID = b.BillingLaneID
	}
	return a
}

func bindingIdentities(c Config) (map[string]bindingIdentity, error) {
	return bindingIdentitiesFiltered(c, nil)
}

func bindingIdentitiesFiltered(c Config, interested map[string]bindingIdentity) (map[string]bindingIdentity, error) {
	out := map[string]bindingIdentity{}
	if c.Providers != nil {
		d := c.Providers.Desired
		routes := make(map[string]providerconfig.Route, len(d.Routes))
		for _, route := range d.Routes {
			routes[route.ID] = route
		}
		for _, binding := range d.Bindings {
			if interested != nil {
				if _, ok := interested[binding.ID]; !ok {
					continue
				}
			}
			route, ok := routes[binding.RouteID]
			if !ok {
				return nil, bindingIdentityConflict(binding.ID, "saved model binding route is missing")
			}
			out[binding.ID] = bindingIdentity{AccountID: route.AccountID, RouteID: route.ID, RouteTypeID: route.TypeID, VendorModelID: binding.VendorModelID, Mode: binding.Mode, BillingLaneID: binding.BillingLaneID}
		}
		return out, nil
	}
	for _, binding := range c.Bindings {
		id := string(binding.Coordinate.ModelBindingID)
		if id == "" {
			continue
		}
		if interested != nil {
			if _, ok := interested[id]; !ok {
				continue
			}
		}
		out[id] = bindingIdentity{AccountID: string(binding.Coordinate.AccountID), RouteID: string(binding.Coordinate.RouteInstanceID), RouteTypeID: string(binding.Coordinate.RouteTypeID), VendorModelID: binding.Coordinate.VendorModelID, Mode: binding.Coordinate.ExecutionMode}
	}
	return out, nil
}

func bindingIdentityConflict(id, reason string) error {
	return configError(seam.CodeConfigConflict, "model_binding_identity_conflict", fmt.Sprintf("Provider binding %q cannot be reused: %s.", id, reason))
}

var _ bindingHistoryReader = (*ledger.ReadTx)(nil)
var _ bindingHistoryReader = (*ledger.WriteTx)(nil)
