package readhttp

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/seam"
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
//
// Each GET on the wire is one unit (attempt.go) whose canonical event is
// written when that attempt is settled: answered, retried, or given up.
func Do(client *http.Client, request *http.Request, route string) (*http.Response, error) {
	return do(client, request, route, false)
}

// DoObserved keeps wire failures at INFO when the caller owns the health report.
// Pacing, the caller's context, the shared budget and retry policy are identical to Do.
func DoObserved(client *http.Client, request *http.Request, route string) (*http.Response, error) {
	return do(client, request, route, true)
}

func do(client *http.Client, request *http.Request, route string, observed bool) (*http.Response, error) {
	var origin string
	var validOrigin bool
	if request != nil {
		origin, validOrigin = originKey(request.URL)
	}
	if client == nil || request == nil || request.URL == nil || request.Method != http.MethodGet ||
		(request.Body != nil && request.Body != http.NoBody) || !validRoute(route) || !validOrigin {
		return nil, ErrNotReadOnly
	}
	ctx, cancel := context.WithTimeout(request.Context(), maxDuration)
	// Credentials must not follow a redirect to a different destination.
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r := &read{ctx: ctx, client: &safeClient, request: request, route: route, origin: origin, gate: gateFor(origin), failureReportedByCaller: observed}
	if diag.UnitFrom(ctx) == nil {
		r.trace = seam.NewOpaqueID()
	}
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		response, retry, err := r.attempt(attempt)
		if retry {
			continue
		}
		if err != nil || response == nil {
			cancel()
			if err == nil {
				err = ErrTransport
			}
			// The attempt has ended: its event recorded this failure.
			return nil, withRef(err, r.last)
		}
		return finish(response, cancel), nil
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
