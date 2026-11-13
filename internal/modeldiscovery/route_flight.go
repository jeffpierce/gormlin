package modeldiscovery

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completion carries detached observation data, never a credential or lease.
// Closing done publishes the one owner's result to independently cancellable
// callers. No waiter can cancel that owner's provider request.
type routeFlight struct {
	done        chan struct{}
	observation []byte
	err         error
}

// RefreshRoute shares an already-running exact read. A caller for changed
// configuration or route coordinates waits, then starts its own exact read; it
// never adopts the older inventory as current.
func (a *Authority) RefreshRoute(ctx context.Context, revision uint64, route RouteCoordinate) (RouteObservation, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if a == nil || a.homes == nil || a.runtime == nil {
		return RouteObservation{}, &Error{Cause: "authority_unavailable"}
	}
	if revision == 0 || !validRoute(route) {
		return RouteObservation{}, &Error{Cause: "invalid_route"}
	}
	// A lane job that waits for a listing names it in its hold receipt.
	listingStarted := time.Now()
	defer func() { depwait.Record(ctx, "model discovery route listing", time.Since(listingStarted)) }()
	ctx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()
	for {
		if ctx.Err() != nil {
			return RouteObservation{}, &Error{Cause: classifyRoute(ctx.Err())}
		}
		a.mu.Lock()
		active, busy := a.flights[route.RouteInstanceID]
		if !busy {
			if len(a.flights) >= MaxConcurrentRefreshes {
				a.mu.Unlock()
				return RouteObservation{}, &Error{Cause: "refresh_capacity"}
			}
			id := seam.NewOpaqueID()
			coordinate := route
			completion := &routeFlight{done: make(chan struct{})}
			a.flights[route.RouteInstanceID] = flight{ID: id, Route: &coordinate, Revision: revision, Completion: completion}
			a.mu.Unlock()
			return a.runRouteFlight(ctx, revision, route, id, completion)
		}
		a.mu.Unlock()
		if active.Route == nil || active.Completion == nil {
			return RouteObservation{}, &Error{Cause: "route_busy"}
		}
		exact := *active.Route == route && active.Revision == revision
		started := time.Now()
		a.log.Info("route model discovery waiting", "module", string(seam.ModuleModelDiscovery),
			"observation_id", active.ID, "route_instance_id", route.RouteInstanceID,
			"route_generation", route.RouteGeneration, "configuration_revision", revision,
			"active_configuration_revision", active.Revision, "same_observation", exact)
		select {
		case <-ctx.Done():
			return RouteObservation{}, &Error{Cause: classifyRoute(ctx.Err())}
		case <-active.Completion.done:
		}
		if !exact {
			continue
		}
		var observed RouteObservation
		if json.Unmarshal(active.Completion.observation, &observed) != nil {
			return RouteObservation{}, &Error{Cause: "observation_invalid"}
		}
		a.log.Info("route model discovery joined", "module", string(seam.ModuleModelDiscovery),
			"observation_id", active.ID, "route_instance_id", route.RouteInstanceID,
			"route_generation", route.RouteGeneration, "configuration_revision", revision,
			"outcome", observed.Outcome, "cause", observed.Cause,
			"wait_ms", time.Since(started).Milliseconds())
		return observed, active.Completion.err
	}
}

func (a *Authority) runRouteFlight(ctx context.Context, revision uint64, route RouteCoordinate,
	id seam.OpaqueID, completion *routeFlight) (RouteObservation, error) {
	observed := RouteObservation{}
	var err error = &Error{Cause: "refresh_interrupted"}
	defer func() { a.finishRouteFlight(route.RouteInstanceID, id, completion, observed, err) }()
	observed, err = a.refreshRoute(ctx, revision, route, id)
	return observed, err
}

func (a *Authority) finishRouteFlight(routeID, id seam.OpaqueID, completion *routeFlight, observed RouteObservation, err error) {
	encoded, encodeErr := json.Marshal(observed)
	if encodeErr != nil {
		err = &Error{Cause: "observation_invalid"}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	completion.observation, completion.err = encoded, err
	if active, exists := a.flights[routeID]; exists && active.ID == id {
		delete(a.flights, routeID)
	}
	close(completion.done)
}
