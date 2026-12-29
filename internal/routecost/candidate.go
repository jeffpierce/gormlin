package routecost

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cache lifetimes: 5m and 1h as the usage log counts them (CacheWrite5m/1h
// tokens), and 30m, the lifetime of every write on an OpenAI route.
const (
	ttl5m  = "5m"
	ttl1h  = "1h"
	ttl30m = "30m"
)

func ttlDuration(ttl string) time.Duration {
	switch ttl {
	case ttl5m:
		return 5 * time.Minute
	case ttl30m:
		return 30 * time.Minute
	case ttl1h:
		return time.Hour
	}
	return 0
}

// requestedTTL is the cache lifetime a route's requests ask for when its
// usage counts writes without a lifetime split. Gormlin never asks OpenAI for
// a lifetime: the Responses and Chat Completions bodies carry no
// prompt_cache_options or prompt_cache_retention
// (internal/provider/openai/responses_request.go:66-91, request.go:107-144),
// and the Codex app-server is sent none (turn/start events.go:65-71,
// thread/start continuation.go:56-60) and sets none itself (openai/codex
// app-server turn_processor.rs:700, prompt_cache_ttl: None; core client.rs:1176-1178
// sends prompt_cache_options only when set; main 55897425, 2026-11-06). OpenAI's
// prompt-caching guide: for GPT-5.6 and later, omitting the TTL is the default
// "30m" minimum lifetime, written at the published 30m-write rate; Auto offers
// only current models, all of that generation. Anthropic usage splits its
// writes by lifetime, so it never needs this.
func requestedTTL(route seam.RouteModelIntent) string {
	switch route.RouteTypeID {
	case "RT-OPENAI-API-HTTP", "RT-OPENAI-SUBSCRIPTION-APPSERVER":
		return ttl30m
	}
	return ""
}

// writeTTL is the lifetime of the newest cache write in history by model
// (any model when ""): "1h" or "5m" from the split counts, "" when no write
// was counted split by lifetime.
func writeTTL(history []seam.UsageAttemptView, model string) string {
	for _, v := range history {
		if model != "" && modelOf(v) != model {
			continue
		}
		c := v.Counters
		switch {
		case c.CacheWrite1hTokens != nil && *c.CacheWrite1hTokens > 0:
			return ttl1h
		case c.CacheWrite5mTokens != nil && *c.CacheWrite5mTokens > 0:
			return ttl5m
		}
	}
	return ""
}

// servedAt is when the provider took the request (its cache was read or
// written then): the effect time, else dispatch, else admission.
func servedAt(v seam.UsageAttemptView) time.Time {
	switch {
	case v.EffectAt != nil:
		return *v.EffectAt
	case v.DispatchedAt != nil:
		return *v.DispatchedAt
	}
	return v.Attribution.AdmittedAt
}

// candidate prices member i. It is warm when its model served this
// conversation within the lifetime it last wrote with; its cache then holds
// the prefix only as far as that model's own last request, so that much is a
// cache read and what other models' turns added since is written. Cold, the
// whole prefix is written at the conversation's write lifetime. The reply
// that joins the prefix is new input and the expected output is output.
func (e *Estimator) candidate(ctx context.Context, base seam.UsageAttemptView, pool routing.Pool, i int,
	history []seam.UsageAttemptView, in routing.CostInputs, now time.Time) routing.CandidateCost {
	m := pool.Members[i]
	model := m.Route.VendorModelID
	c := routing.CandidateCost{Member: i, Model: model, Level: m.LevelOf(), LastServedSeconds: -1}
	if c.TTL = writeTTL(history, model); c.TTL == "" {
		c.TTL = requestedTTL(m.Route)
	}
	var last *seam.UsageAttemptView
	for k := range history {
		if modelOf(history[k]) == model {
			last = &history[k]
			break
		}
	}
	if last != nil {
		ago := now.Sub(servedAt(*last))
		c.LastServedSeconds = int64(ago.Seconds())
		c.Warm = c.TTL != "" && ago < ttlDuration(c.TTL)
	}
	counters := seam.UsageCounters{InputTokens: i64(in.SizeTokens()), OutputTokens: i64(in.ExpectedOutput),
		CacheReadTokens: i64(0), CacheWriteTokens: i64(0), CacheWrite5mTokens: i64(0), CacheWrite1hTokens: i64(0)}
	switch {
	case in.PrefixTokens == 0:
	case c.Warm:
		c.CachedTokens = min(*last.Counters.InputTokens, in.PrefixTokens)
		counters.CacheReadTokens = i64(c.CachedTokens)
		addWrite(&counters, in.PrefixTokens-c.CachedTokens, c.TTL)
	default:
		ttl := in.WriteTTL
		if ttl == "" {
			ttl = requestedTTL(m.Route)
		}
		addWrite(&counters, in.PrefixTokens, ttl)
	}
	quoted := hypothetical(base, m.Route, counters, now)
	if last != nil {
		quoted.ObservedDestination = destinationOn(*last, m.Route)
	}
	quote, why := e.quote.Quote(ctx, quoted)
	if why != "" {
		c.Unpriced = why
		return c
	}
	if quote.Amount == nil {
		c.Unpriced = "price_not_worked_out:" + strings.Join(quote.MissingCategories, ",")
		return c
	}
	c.CostUSD = *quote.Amount
	return c
}

// addWrite counts n written tokens at lifetime ttl: Anthropic's 5m and 1h
// are priced by their own rates; any other lifetime (OpenAI's 30m) by the
// vendor's single cache-write rate, so the split counts are left unset.
func addWrite(c *seam.UsageCounters, n int64, ttl string) {
	if n <= 0 {
		return
	}
	*c.CacheWriteTokens += n
	switch ttl {
	case ttl5m:
		*c.CacheWrite5mTokens += n
	case ttl1h:
		*c.CacheWrite1hTokens += n
	default:
		c.CacheWrite5mTokens, c.CacheWrite1hTokens = nil, nil
	}
}

// hypothetical is base's attribution moved to route: the same account,
// payer, billing class and observed service tier, this model and these
// counters, served now. Nothing from base's reply (images, recorded cost,
// host estimate) is carried.
func hypothetical(base seam.UsageAttemptView, route seam.RouteModelIntent, counters seam.UsageCounters, now time.Time) seam.UsageAttemptView {
	v := seam.UsageAttemptView{Attribution: base.Attribution, Counters: counters, Coverage: "complete", Outcome: base.Outcome}
	v.Attribution.AttemptID = "route-cost-quote"
	v.Attribution.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: route}
	b := &v.Attribution.SelectedBinding
	b.AccountID, b.RouteInstanceID, b.RouteTypeID, b.RouteGeneration = route.AccountID, route.RouteInstanceID, route.RouteTypeID, route.RouteGeneration
	b.VendorModelID, b.ExecutionMode = route.VendorModelID, route.ExecutionMode
	v.Attribution.ModelWindow = nil
	if base.LastObservation != nil {
		v.LastObservation = &seam.UsageObservation{ObservedServiceTier: base.LastObservation.ObservedServiceTier}
	}
	at := now.UTC()
	v.EffectAt, v.DispatchedAt, v.FinishedAt = &at, &at, &at
	return v
}

// destinationOn is where the serving endpoint reported this model ran the last
// time it served the conversation on the same account and route; valuation
// prefers it to the model's name (usagevaluation/ollama_execution.go). A run on
// another route says nothing about this one.
func destinationOn(last seam.UsageAttemptView, route seam.RouteModelIntent) seam.ObservedDestination {
	b := last.Attribution.SelectedBinding
	if b.AccountID != route.AccountID || b.RouteInstanceID != route.RouteInstanceID || b.VendorModelID != route.VendorModelID {
		return ""
	}
	return last.ObservedDestination
}

func i64(n int64) *int64 { return &n }

func itoa(n int) string { return strconv.Itoa(n) }
