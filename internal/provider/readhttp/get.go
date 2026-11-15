package readhttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
)

const (
	maxAttempts = 3
	maxDuration = 15 * time.Second
	baseDelay   = 500 * time.Millisecond
	maxDelay    = 2 * time.Second
)

var (
	ErrNotReadOnly = errors.New("read-only GET required")
	ErrTransport   = errors.New("read-only provider transport failed")
)

type cancellingBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (b *cancellingBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.cancel)
	return err
}

// Do admits only bodyless GETs. It owns the per-origin pace and transient
// retries; callers retain status mapping, body bounds, and inventory decoding.
// The returned body's Close releases the 15-second request budget.
func Do(client *http.Client, request *http.Request, route string) (*http.Response, error) {
	var origin string
	var validOrigin bool
	if request != nil {
		origin, validOrigin = originKey(request.URL)
	}
	if client == nil || request == nil || request.URL == nil || request.Method != http.MethodGet ||
		(request.Body != nil && request.Body != http.NoBody) || !validRoute(route) || !validOrigin {
		return nil, ErrNotReadOnly
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(request.Context(), maxDuration)
	gate := gateFor(origin)
	// Credentials must not follow a redirect to a different destination.
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var queued time.Duration
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		waited, err := gate.wait(ctx)
		queued += waited
		if err != nil {
			cancel()
			logDone(route, origin, attempt-1, 0, queued, started, errorCode(err))
			return nil, err
		}
		response, err := safeClient.Do(request.Clone(ctx))
		if err != nil {
			if ctx.Err() != nil {
				cancel()
				logDone(route, origin, attempt, 0, queued, started, "cancelled")
				return nil, ctx.Err()
			}
			delay := retryDelay(attempt)
			if attempt == maxAttempts || !fitsBudget(ctx, delay) || !waitBackoff(ctx, delay) {
				contextErr := ctx.Err()
				cancel()
				if contextErr != nil {
					logDone(route, origin, attempt, 0, queued, started, "cancelled")
					return nil, contextErr
				}
				logDone(route, origin, attempt, 0, queued, started, "transport")
				// Keep the last connection error under ErrTransport so a caller
				// can tell a refused or unresolvable connection from one that
				// failed after the request was written.
				return nil, fmt.Errorf("%w: %w", ErrTransport, err)
			}
			logRetry(route, origin, attempt, 0, "transport", delay)
			continue
		}
		if !retryStatus(response.StatusCode) {
			logDone(route, origin, attempt, response.StatusCode, queued, started, "completed")
			return finish(response, cancel), nil
		}
		delay := retryDelay(attempt)
		providerDelay := parseRetryAfter(response.Header.Get("Retry-After"))
		serverError := response.StatusCode >= 500 && response.StatusCode <= 599
		if providerDelay > delay && (response.StatusCode == http.StatusTooManyRequests || serverError) {
			delay = providerDelay
		}
		if response.StatusCode == http.StatusTooManyRequests || (serverError && providerDelay > 0) {
			gate.pauseFor(delay)
			slog.Info("provider read route paused", "module", "provider.readhttp", "route", route, "origin", origin,
				"attempt", attempt, "status", response.StatusCode, "retry_after_ms", delay.Milliseconds())
		}
		if attempt == maxAttempts || !fitsBudget(ctx, delay) {
			logDone(route, origin, attempt, response.StatusCode, queued, started, "provider_status")
			return finish(response, cancel), nil
		}
		if response.Body != nil {
			response.Body.Close()
		}
		logRetry(route, origin, attempt, response.StatusCode, "provider_status", delay)
		if !waitBackoff(ctx, delay) {
			cancel()
			logDone(route, origin, attempt, response.StatusCode, queued, started, "cancelled")
			return nil, ctx.Err()
		}
	}
	cancel()
	return nil, ErrTransport
}

func finish(response *http.Response, cancel context.CancelFunc) *http.Response {
	if response.Body == nil {
		cancel()
		return response
	}
	response.Body = &cancellingBody{ReadCloser: response.Body, cancel: cancel}
	return response
}

func retryStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500 && status <= 599
}

func retryDelay(attempt int) time.Duration {
	delay := baseDelay << (attempt - 1)
	if delay > maxDelay {
		delay = maxDelay
	}
	return delay + time.Duration(rand.Int63n(int64(delay/2)))
}

// FromHeaders retains over-24-hour hints as a bounded long cooldown. The
// legacy Milliseconds helper discards them, which would trigger fast retries.
func parseRetryAfter(raw string) time.Duration {
	if ms := retryafter.FromHeaders(http.Header{"Retry-After": []string{raw}}, time.Now()); ms != nil {
		return time.Duration(*ms) * time.Millisecond
	}
	return 0
}

func fitsBudget(ctx context.Context, delay time.Duration) bool {
	deadline, ok := ctx.Deadline()
	return !ok || time.Until(deadline) > delay+routeInterval
}

func waitBackoff(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func validRoute(route string) bool {
	if route == "" || len(route) > 80 {
		return false
	}
	for _, r := range route {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func errorCode(err error) string {
	if errors.Is(err, ErrCoolingDown) {
		return "cooldown"
	}
	return "cancelled"
}

func logRetry(route, origin string, attempt, status int, cause string, delay time.Duration) {
	slog.Info("provider read retry", "module", "provider.readhttp", "route", route, "origin", origin,
		"attempt", attempt, "status", status, "cause", cause, "backoff_ms", delay.Milliseconds())
}

func logDone(route, origin string, attempts, status int, queued time.Duration, started time.Time, cause string) {
	slog.Info("provider read finished", "module", "provider.readhttp", "route", route, "origin", origin,
		"attempts", attempts, "status", status, "queue_ms", queued.Milliseconds(),
		"duration_ms", time.Since(started).Milliseconds(), "cause", cause)
}
