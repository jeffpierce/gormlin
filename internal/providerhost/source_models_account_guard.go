package providerhost

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sourceModelsAccountListingKey struct {
	accountID, routeInstanceID string
}

type sourceModelsAccountListing struct {
	models      []seam.ProviderModel
	route       SourceModelsAccountRoute
	cause       seam.SourceModelsCause
	detail      string
	completedAt time.Time
}

type sourceModelsAccountFlight struct {
	identity  SourceModelsAccountRoute
	done      chan struct{}
	startedAt time.Time
	waiters   uint64
	listing   sourceModelsAccountListing
}

type sourceModelsSuppressionWindow struct {
	count     uint64
	startedAt time.Time
	lastInfo  time.Time
}

type sourceModelsAccountListingGuard struct {
	mu         sync.Mutex
	minimumAge time.Duration
	retained   map[sourceModelsAccountListingKey]sourceModelsAccountListing
	inFlight   map[sourceModelsAccountListingKey]*sourceModelsAccountFlight
	suppressed map[sourceModelsAccountListingKey]*sourceModelsSuppressionWindow
}

func newSourceModelsAccountListingGuard(minimumAge time.Duration) sourceModelsAccountListingGuard {
	return sourceModelsAccountListingGuard{minimumAge: minimumAge}
}

// listAccount resolves the current route before consulting retention. Reuse is
// scoped to that route instance and the reply keeps its original coordinates,
// so consumers can see when a retained inventory predates a generation change.
func (c *SourceModelsCommand) listAccount(ctx context.Context,
	request seam.SourceModelsRequest) ([]seam.ProviderModel, SourceModelsAccountRoute, seam.SourceModelsCause) {
	if c.accounts == nil || (request.RouteInstanceID != "" && c.accountsExact == nil) {
		c.logAccount(request, "", "", seam.SourceModelsCauseUnsupported, "account_resolver_unwired", 0)
		return nil, SourceModelsAccountRoute{}, seam.SourceModelsCauseUnsupported
	}
	route, err := c.resolveAccountRequest(ctx, request)
	if err != nil {
		cause, detail := accountCause(ctx, err)
		c.logAccount(request, route.RouteTypeID, route.RouteInstanceID, cause, detail, 0)
		return nil, route, cause
	}
	key := sourceModelsAccountListingKey{accountID: route.AccountID, routeInstanceID: route.RouteInstanceID}
	return c.guardedAccountListing(ctx, request, key, route)
}

func (c *SourceModelsCommand) resolveAccountRequest(ctx context.Context,
	request seam.SourceModelsRequest) (SourceModelsAccountRoute, error) {
	if request.RouteInstanceID != "" {
		return c.accountsExact(ctx, request.AccountID, request.RouteInstanceID)
	}
	return c.accounts(ctx, request.AccountID)
}

func (c *SourceModelsCommand) guardedAccountListing(ctx context.Context,
	request seam.SourceModelsRequest, key sourceModelsAccountListingKey,
	route SourceModelsAccountRoute) ([]seam.ProviderModel, SourceModelsAccountRoute, seam.SourceModelsCause) {
	guard := &c.accountListings
	now := c.now()
	guard.mu.Lock()
	guard.ensureMaps()
	retained, hasRetained := guard.retained[key]
	// "Ollama is not running" is no answer to keep: it can run again at once.
	if !request.Force && hasRetained && retained.route.CauseDetail != ollamalocal.Cause && now.Sub(retained.completedAt) < guard.interval() {
		guard.mu.Unlock()
		age := nonnegativeDuration(now.Sub(retained.completedAt))
		c.logSuppressedListing(request, key, route, "minimum_interval", "retained", age, retained.cause, 0)
		return retained.result("retained", age)
	}
	if flight := guard.inFlight[key]; flight != nil {
		flight.waiters++
		waiters := flight.waiters
		same := sameAccountListingIdentity(flight.identity, route)
		guard.mu.Unlock()
		c.logSuppressedListing(request, key, route, accountFlightCause(same), "coalesced", 0, "", waiters)
		select {
		case <-flight.done:
			if !same {
				if ctx.Err() != nil {
					return nil, route, seam.SourceModelsCauseProviderUnavailable
				}
				request.Force = true
				return c.listAccount(ctx, request)
			}
			age := nonnegativeDuration(c.now().Sub(flight.listing.completedAt))
			return flight.listing.result("coalesced", age)
		case <-ctx.Done():
			return nil, route, seam.SourceModelsCauseProviderUnavailable
		}
	}
	flight := &sourceModelsAccountFlight{done: make(chan struct{}), startedAt: now, identity: route}
	guard.inFlight[key] = flight
	trigger := "first_observation"
	if hasRetained {
		trigger = "retention_expired"
	}
	if request.Force {
		trigger = "operator_refresh"
	}
	guard.mu.Unlock()

	listing := c.performAccountListing(ctx, request, route, trigger)
	listing.completedAt = c.now()
	guard.mu.Lock()
	flight.listing = listing
	guard.retained[key] = listing
	delete(guard.inFlight, key)
	close(flight.done)
	guard.mu.Unlock()
	return listing.result("", 0)
}

func (g *sourceModelsAccountListingGuard) ensureMaps() {
	if g.retained == nil {
		g.retained = make(map[sourceModelsAccountListingKey]sourceModelsAccountListing)
	}
	if g.inFlight == nil {
		g.inFlight = make(map[sourceModelsAccountListingKey]*sourceModelsAccountFlight)
	}
	if g.suppressed == nil {
		g.suppressed = make(map[sourceModelsAccountListingKey]*sourceModelsSuppressionWindow)
	}
}

func (g *sourceModelsAccountListingGuard) interval() time.Duration {
	if g.minimumAge <= 0 {
		return 60 * time.Second
	}
	return g.minimumAge
}

func (l sourceModelsAccountListing) result(servedFrom string,
	age time.Duration) ([]seam.ProviderModel, SourceModelsAccountRoute, seam.SourceModelsCause) {
	models := append([]seam.ProviderModel(nil), l.models...)
	route := l.route
	route.ServedFrom = servedFrom
	if servedFrom != "" {
		route.Age = sourceModelsAge(age)
	}
	return models, route, l.cause
}

func (c *SourceModelsCommand) performAccountListing(ctx context.Context,
	request seam.SourceModelsRequest, route SourceModelsAccountRoute,
	trigger string) sourceModelsAccountListing {
	started := c.now()
	models, cause, detail := c.listAccountArm(ctx, request, &route, sourceModelsArmFor(route.RouteTypeID))
	if cause == "" && len(models) > seam.ProviderModelLimit {
		cause, detail = seam.SourceModelsCauseInventoryInvalid, "inventory_limit_exceeded"
	}
	if cause != "" {
		models = nil
	}
	duration := c.now().Sub(started)
	decision := "network_listing_completed"
	if !route.ListingAttempted {
		decision = "listing_refused_before_provider_call"
	}
	attrs := []any{"module", "providerhost",
		"operation_id", string(request.CommandID), "decision", decision,
		"cause", trigger, "cause_type", string(cause), "cause_detail", route.CauseDetail,
		"account_id", route.AccountID, "route_type_id", route.RouteTypeID,
		"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
		"config_revision", route.ConfigRevision, "duration_ms", duration.Milliseconds(),
		"model_count", len(models), "force", request.Force, "detail", detail}
	if route.ListingAttempted {
		c.log.Info("provider model listing", attrs...)
	} else {
		c.log.Debug("source models account listing", attrs...)
	}
	return sourceModelsAccountListing{models: append([]seam.ProviderModel(nil), models...),
		route: route, cause: cause, detail: detail}
}

func (c *SourceModelsCommand) logSuppressedListing(request seam.SourceModelsRequest,
	key sourceModelsAccountListingKey, route SourceModelsAccountRoute, cause, servedFrom string, age time.Duration,
	causeType seam.SourceModelsCause, waiters uint64) {
	now := c.now()
	c.log.Debug("source models account listing suppression",
		"module", "providerhost", "operation_id", string(request.CommandID),
		"decision", "listing_suppressed", "cause", cause, "served_from", servedFrom,
		"age_ms", age.Milliseconds(), "cause_type", string(causeType),
		"account_id", key.accountID, "route_type_id", route.RouteTypeID,
		"route_instance_id", key.routeInstanceID, "in_flight_waiters", waiters)

	guard := &c.accountListings
	guard.mu.Lock()
	guard.ensureMaps()
	window := guard.suppressed[key]
	if window == nil {
		window = &sourceModelsSuppressionWindow{startedAt: now, lastInfo: now}
		guard.suppressed[key] = window
	}
	window.count++
	if now.Sub(window.lastInfo) < 60*time.Second {
		guard.mu.Unlock()
		return
	}
	count, duration := window.count, now.Sub(window.startedAt)
	window.count, window.startedAt, window.lastInfo = 0, now, now
	guard.mu.Unlock()
	c.log.Info("source models account suppression summary", "module", "providerhost",
		"operation_id", string(request.CommandID), "decision", "repeated_listing_suppressed",
		"cause", "minimum_interval_or_in_flight_coalescing", "account_id", key.accountID,
		"route_type_id", route.RouteTypeID, "route_instance_id", key.routeInstanceID,
		"suppressed_requests", count, "window_ms", duration.Milliseconds())
}

func sourceModelsAge(age time.Duration) string {
	return nonnegativeDuration(age).Round(time.Second).String()
}

func nonnegativeDuration(age time.Duration) time.Duration {
	if age < 0 {
		return 0
	}
	return age
}
