package providergeneration

import (
	"context"
	"encoding/json"
	"math"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

type historyEntry struct {
	accountID     string
	routeTypeID   string
	identityKnown bool
	maxGeneration int64
}
type persistedCoordinate struct {
	RouteInstanceID string `json:"route_instance_id"`
	AccountID       string `json:"account_id"`
	RouteTypeID     string `json:"route_type_id"`
	RouteGeneration int    `json:"route_generation"`
}
type persistedBinding struct {
	Coordinate persistedCoordinate `json:"Coordinate"`
}
type persistedRoute struct {
	ID        string `json:"route_instance_id"`
	AccountID string `json:"account_id"`
	TypeID    string `json:"route_type_id"`
}
type persistedDesired struct {
	Routes []persistedRoute `json:"routes"`
}
type persistedProviders struct {
	Desired          persistedDesired `json:"desired"`
	RouteGenerations map[string]int   `json:"route_generations"`
}
type persistedSnapshot struct {
	Bindings  []json.RawMessage   `json:"Bindings"`
	Providers *persistedProviders `json:"Providers"`
}

func historicalRoutes(ctx context.Context, tx *ledger.WriteTx) (map[string]historyEntry, error) {
	entries := make(map[string]historyEntry)
	rows, err := tx.Query(ctx, "SELECT snapshot_json FROM configuration_revisions")
	if err != nil {
		return nil, failure(CodeStorage)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, failure(CodeStorage)
		}
		if len(raw) == 0 {
			return nil, failure(CodeStorage)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var snap persistedSnapshot
		if err := json.Unmarshal([]byte(raw), &snap); err != nil {
			return nil, failure(CodeStorage)
		}
		if snap.Providers != nil {
			if err := addProviderHistory(entries, *snap.Providers); err != nil {
				return nil, err
			}
			continue
		}
		for _, bindingRaw := range snap.Bindings {
			var binding persistedBinding
			if err := json.Unmarshal(bindingRaw, &binding); err != nil {
				return nil, failure(CodeStorage)
			}
			coordinate := binding.Coordinate
			if coordinate.RouteInstanceID == "" {
				var flat persistedCoordinate
				if err := json.Unmarshal(bindingRaw, &flat); err != nil {
					return nil, failure(CodeStorage)
				}
				coordinate = flat
			}
			if coordinate.RouteInstanceID == "" {
				return nil, failure(CodeStorage)
			}
			if err := addHistory(entries, coordinate.RouteInstanceID, coordinate.AccountID, coordinate.RouteTypeID, int64(coordinate.RouteGeneration)); err != nil {
				return nil, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, failure(CodeStorage)
	}
	return entries, nil
}

func addProviderHistory(entries map[string]historyEntry, providers persistedProviders) error {
	desiredIDs := make(map[string]bool)
	for _, route := range providers.Desired.Routes {
		if route.ID == "" || route.AccountID == "" || route.TypeID == "" {
			return failure(CodeStorage)
		}
		desiredIDs[route.ID] = true
		generation := int64(0)
		if value, ok := providers.RouteGenerations[route.ID]; ok {
			if value <= 0 {
				return failure(CodeStorage)
			}
			generation = int64(value)
		}
		if err := addHistory(entries, route.ID, route.AccountID, route.TypeID, generation); err != nil {
			return err
		}
	}
	for routeID, generation := range providers.RouteGenerations {
		if routeID == "" || generation <= 0 || !desiredIDs[routeID] {
			return failure(CodeStorage)
		}
	}
	return nil
}

func addHistory(entries map[string]historyEntry, id, account, routeType string, generation int64) error {
	entry := entries[id]
	if err := addHistoryEntry(&entry, id, account, routeType, generation); err != nil {
		return err
	}
	entries[id] = entry
	return nil
}
func addHistoryEntry(entry *historyEntry, id, account, routeType string, generation int64) error {
	if generation < 0 || generation > math.MaxInt64 {
		return failure(CodeOverflow)
	}
	if generation == 0 && (account == "" || routeType == "") {
		return failure(CodeStorage)
	}
	if entry.identityKnown && (account != "" || routeType != "") && (entry.accountID != account || entry.routeTypeID != routeType) {
		return failure(CodeIdentityConflict)
	}
	if account != "" || routeType != "" {
		if account == "" || routeType == "" {
			return failure(CodeIdentityConflict)
		}
		entry.accountID, entry.routeTypeID, entry.identityKnown = account, routeType, true
	}
	if generation > entry.maxGeneration {
		entry.maxGeneration = generation
	}
	return nil
}

func counterRows(ctx context.Context, tx *ledger.WriteTx) (map[string]historyEntry, error) {
	entries := make(map[string]historyEntry)
	rows, err := tx.Query(ctx, "SELECT route_instance_id,account_id,route_type_id,generation FROM provider_generation_counters")
	if err != nil {
		return nil, failure(CodeStorage)
	}
	defer rows.Close()
	for rows.Next() {
		var id, account, routeType string
		var generation int64
		if err := rows.Scan(&id, &account, &routeType, &generation); err != nil {
			return nil, failure(CodeStorage)
		}
		if id == "" || account == "" || routeType == "" {
			return nil, failure(CodeStorage)
		}
		if err := addHistory(entries, id, account, routeType, generation); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, failure(CodeStorage)
	}
	return entries, nil
}
func mergeHistory(all, extra map[string]historyEntry) error {
	for id, entry := range extra {
		current := all[id]
		if entry.identityKnown {
			if err := addHistoryEntry(&current, id, entry.accountID, entry.routeTypeID, entry.maxGeneration); err != nil {
				return err
			}
		} else if entry.maxGeneration > 0 {
			if err := addHistoryEntry(&current, id, "", "", entry.maxGeneration); err != nil {
				return err
			}
		}
		all[id] = current
	}
	return nil
}
