package routecost

import (
	"context"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cache lifetimes as the usage log counts them (CacheWrite5m/1h tokens).
const (
	ttl5m = "5m"
	ttl1h = "1h"
)

func ttlDuration(ttl string) time.Duration {
	switch ttl {
	case ttl5m:
		return 5 * time.Minute
	case ttl1h:
		return time.Hour
	}
	return 0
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

// candidate prices member i: warm when its model served this conversation
// within the lifetime it last wrote with; the prefix is then a cache read,
// otherwise a cache write at the conversation's write lifetime. The reply
// that joins the prefix is new input and the expected output is output.
func (e *Estimator) candidate(ctx context.Context, base seam.UsageAttemptView, pool routing.Pool, i int,
	history []seam.UsageAttemptView, in routing.CostInputs, now time.Time) routing.CandidateCost {
	m := pool.Members[i]
	model := m.Route.VendorModelID
	c := routing.CandidateCost{Member: i, Model: model, Level: m.LevelOf(), LastServedSeconds: -1}
	c.TTL = writeTTL(history, model)
	for _, v := range history {
		if modelOf(v) == model {
			ago := now.Sub(servedAt(v))
			c.LastServedSeconds = int64(ago.Seconds())
			c.Warm = c.TTL != "" && ago < ttlDuration(c.TTL)
			break
		}
	}
	counters := seam.UsageCounters{InputTokens: i64(in.PrefixTokens + in.NewInputTokens), OutputTokens: i64(in.ExpectedOutput),
		CacheReadTokens: i64(0), CacheWriteTokens: i64(0), CacheWrite5mTokens: i64(0), CacheWrite1hTokens: i64(0)}
	switch {
	case in.PrefixTokens == 0:
	case c.Warm:
		counters.CacheReadTokens = i64(in.PrefixTokens)
	case in.WriteTTL == ttl1h:
		counters.CacheWriteTokens, counters.CacheWrite1hTokens = i64(in.PrefixTokens), i64(in.PrefixTokens)
	case in.WriteTTL == ttl5m:
		counters.CacheWriteTokens, counters.CacheWrite5mTokens = i64(in.PrefixTokens), i64(in.PrefixTokens)
	default:
		// Writes this conversation counted without a lifetime split (or none):
		// the vendor's single cache-write rate prices them.
		counters.CacheWriteTokens, counters.CacheWrite5mTokens, counters.CacheWrite1hTokens = i64(in.PrefixTokens), nil, nil
	}
	quote, why := e.quote.Quote(ctx, hypothetical(base, m.Route, counters, now))
	if why != "" {
		c.Unpriced = why
		return c
	}
	c.CostUSD = *quote.Amount
	return c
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

func i64(n int64) *int64 { return &n }

func itoa(n int) string { return strconv.Itoa(n) }
