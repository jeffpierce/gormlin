package websearch

import (
	"context"
	"errors"
	"log/slog"
	"math/rand"
	"net/http"
	"time"
)

const (
	maxSearchAttempts = 3
	baseRetryDelay    = 400 * time.Millisecond
	maxRetryDelay     = 4 * time.Second
)

// searchWithRetry only retries Brave's read-only GET. Every attempt, including
// retries, reserves a new slot in the same process-wide rate gate. The call has
// no time limit of its own; only the caller's stop or deadline ends it early.
func searchWithRetry(ctx context.Context, cfg handlerConfig, callID, key, query string, count int) (braveResponse, int, time.Duration, int, error) {
	var empty braveResponse
	var queuedTotal time.Duration
	for attempt := 1; attempt <= maxSearchAttempts; attempt++ {
		queued, err := cfg.gate.wait(ctx)
		queuedTotal += queued
		if err != nil {
			return empty, 0, queuedTotal, attempt - 1, err
		}
		reply, status, err := callBrave(ctx, cfg.client, cfg.endpoint, key, query, count)
		if err == nil {
			return reply, status, queuedTotal, attempt, nil
		}
		if ctx.Err() != nil {
			return empty, status, queuedTotal, attempt, ctx.Err()
		}
		var provider braveFailure
		if errors.As(err, &provider) && provider.status == http.StatusTooManyRequests && provider.retryAfter > 0 {
			cfg.gate.pauseFor(provider.retryAfter)
			slog.InfoContext(ctx, "web search provider pause", "module", "tools.web_search", "tool_call_id", callID,
				"attempt", attempt, "retry_after_ms", provider.retryAfter.Milliseconds())
		}
		delay, retryable := nextRetryDelay(attempt, err)
		if !retryable || attempt == maxSearchAttempts || !fitsRetryBudget(ctx, delay) {
			return empty, status, queuedTotal, attempt, err
		}
		slog.InfoContext(ctx, "web search retry scheduled", "module", "tools.web_search", "tool_call_id", callID,
			"attempt", attempt, "status", status, "code", retryCode(err), "backoff_ms", delay.Milliseconds())
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return empty, status, queuedTotal, attempt, ctx.Err()
		}
	}
	return empty, 0, queuedTotal, maxSearchAttempts, errors.New("web search attempts exhausted")
}

func nextRetryDelay(attempt int, err error) (time.Duration, bool) {
	var transport braveTransportFailure
	var provider braveFailure
	if !errors.As(err, &transport) {
		if !errors.As(err, &provider) || (provider.status != http.StatusRequestTimeout && provider.status != http.StatusTooManyRequests && provider.status < 500) {
			return 0, false
		}
	}
	delay := baseRetryDelay << (attempt - 1)
	if delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	delay += time.Duration(rand.Int63n(int64(delay / 2)))
	if provider.status == http.StatusTooManyRequests && provider.retryAfter > delay {
		delay = provider.retryAfter
	}
	return delay, true
}

// fitsRetryBudget reports whether another attempt is taken. A retry waits no
// longer than the shared gate lets any call queue (maxQueueWait): a longer
// Brave Retry-After is reported as the provider's rate limit at once, as the
// gate itself would refuse that slot. A deadline the caller set is honored.
func fitsRetryBudget(ctx context.Context, delay time.Duration) bool {
	if delay+searchInterval > maxQueueWait {
		return false
	}
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > delay+searchInterval
}

func retryCode(err error) string {
	var provider braveFailure
	if errors.As(err, &provider) {
		return provider.code
	}
	return "ERR-WEB-SEARCH-PROVIDER"
}
