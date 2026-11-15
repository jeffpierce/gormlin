package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestProviderPaceKeepsRateLimitOnExactRoute(t *testing.T) {
	p := newProviderPacer(5 * time.Millisecond)
	a := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	b := providerRouteKey{accountID: "account-b", routeID: "route-1"}
	if _, err := p.wait(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	hint := int64(60_000)
	status, delay := p.observe(a, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: "429", ProviderErrorCode: "rate_limit_exceeded", RetryAfterMS: &hint}}}, errors.New("observed HTTP 429"))
	if status != 429 || delay < time.Minute {
		t.Fatalf("429 cooldown: status=%d delay=%s", status, delay)
	}
	p.mu.Lock()
	remaining := time.Until(p.routes[a].blockedUntil)
	confirmed := p.routes[a].confirmedRateLimit
	p.mu.Unlock()
	if remaining < 59*time.Second || !confirmed {
		t.Fatalf("same route lost qualified cooldown: remaining=%s confirmed=%v", remaining, confirmed)
	}
	if _, err := p.wait(context.Background(), b); err != nil {
		t.Fatalf("another account was poisoned: %v", err)
	}
}

func TestProviderPaceUsesTypedRateLimitWithoutHTTPStatus(t *testing.T) {
	p := newProviderPacer(0)
	a := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	b := providerRouteKey{accountID: "account-b", routeID: "route-1"}
	hint := int64(60000)
	decision := p.observeCooldown(a, seam.DispatchOutcome{Failure: &seam.TypedError{Code: seam.CodeRateLimited, UnderlyingCause: seam.UnderlyingCause{RetryAfterMS: &hint}}}, errors.New("rate limited"))
	if decision.status != 0 || decision.delay < time.Minute || decision.cause != "typed_rate_limit" {
		t.Fatalf("typed pacing: %+v", decision)
	}
	if _, err := p.wait(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	if p.observeCooldown(providerRouteKey{}, seam.DispatchOutcome{Failure: &seam.TypedError{Code: seam.CodeRateLimited}}, nil).delay != 0 {
		t.Fatal("missing route acquired a fabricated cooldown")
	}
	if d := p.observeCooldown(b, seam.DispatchOutcome{}, seam.TypedError{Code: seam.CodeRateLimited}); d.delay <= 0 || d.status != 0 {
		t.Fatalf("typed dispatch error did not pace: %+v", d)
	}
}

func TestProviderPaceGeminiInBandFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		code seam.Code
		kind string
	}{
		{"rate limit", seam.CodeRateLimited, "stream_rate_limited"},
		{"server", seam.CodeProviderRejected, "stream_server_error"},
		{"unavailable", seam.CodeProviderRejected, "stream_unavailable"},
		{"deadline", seam.CodeProviderRejected, "stream_deadline_exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProviderPacer(0)
			key := providerRouteKey{accountID: "payer", routeID: "gemini"}
			delay := int64(37000)
			failure := &seam.TypedError{Code: tc.code, UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: tc.kind, ProviderStatus: "200", RetryAfterMS: &delay}}
			result := seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "gemini.streamGenerateContent", ProviderStatus: "200"}}, Failure: failure}
			got := p.observeCooldown(key, result, errors.New("synthetic provider failure"))
			if got.status != 200 || got.delay != 37*time.Second || got.delaySource != "retry_after" {
				t.Fatalf("in-band pacing: %+v", got)
			}
			if _, err := p.wait(context.Background(), providerRouteKey{accountID: "other", routeID: "gemini"}); err != nil {
				t.Fatal(err)
			}
		})
	}
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "payer", routeID: "gemini"}
	ordinary := &seam.TypedError{Code: seam.CodeProviderRejected, UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: "stream_daily_quota_exhausted", ProviderStatus: "200"}}
	if got := p.observeCooldown(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "gemini.streamGenerateContent", ProviderStatus: "200"}}, Failure: ordinary}, errors.New("quota")); got.delay != 0 {
		t.Fatalf("quota was paced: %+v", got)
	}
	rate := &seam.TypedError{Code: seam.CodeRateLimited, UnderlyingCause: seam.UnderlyingCause{Source: "provider.gemini", Type: "stream_rate_limited", ProviderStatus: "200"}}
	conflict := seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "gemini.streamGenerateContent", ProviderStatus: "200"}, {Source: "gemini.generateContent", ProviderStatus: "503"}}, Failure: rate}
	if got := p.observeCooldown(key, conflict, errors.New("contradiction")); got.delay != 0 {
		t.Fatalf("contradictory Gemini evidence paced: %+v", got)
	}
}

func TestProviderPaceSerializesDifferentRoutesOnSameAccount(t *testing.T) {
	p := newProviderPacer(2 * time.Second)
	first := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	second := providerRouteKey{accountID: "account-a", routeID: "route-2"}
	other := providerRouteKey{accountID: "account-b", routeID: "route-1"}
	if _, err := p.wait(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := p.wait(ctx, second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("same-account second route escaped pace: %v", err)
	}
	if _, err := p.wait(context.Background(), other); err != nil {
		t.Fatalf("independent account was held: %v", err)
	}
}

func TestProviderPaceDoesNotCoolKnownQuotaHold(t *testing.T) {
	for _, tc := range []struct{ source, code string }{
		{"openai.responses", "insufficient_quota"},
		{"anthropic.messages", "enforced_spend_limit_reached"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			p := newProviderPacer(0)
			key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
			status, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: tc.source, ProviderStatus: "429", ProviderErrorCode: tc.code}}}, errors.New("observed HTTP 429"))
			if status != 429 || delay != 0 {
				t.Fatalf("quota was treated as a transient cooldown: status=%d delay=%s", status, delay)
			}
			if _, err := p.wait(context.Background(), key); err != nil {
				t.Fatalf("quota classification poisoned future route pace: %v", err)
			}
		})
	}
}

func TestProviderPaceUsesAnthropicQualifiedTemporaryLimit(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	hint := int64(60_000)
	status, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "429", ProviderErrorCode: "rate_limit_error", RetryAfterMS: &hint}}}, errors.New("observed HTTP 429"))
	if status != 429 || delay < time.Minute {
		t.Fatalf("temporary limit cooldown: status=%d delay=%s", status, delay)
	}
	p.mu.Lock()
	state := p.routes[key]
	p.mu.Unlock()
	if !state.confirmedRateLimit || state.lastCause != "qualified_temporary_rate_limit" {
		t.Fatalf("qualified temporary limit not carried into pace: %+v", state)
	}
}

func TestProviderPaceWaitIsCancellable(t *testing.T) {
	p := newProviderPacer(250 * time.Millisecond)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	if _, err := p.wait(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	_, err := p.wait(ctx, key)
	if !errors.Is(err, context.Canceled) || time.Since(started) > 100*time.Millisecond {
		t.Fatalf("cancelled request waited for provider slot: %v", err)
	}
}

func TestProviderPaceIgnoresNonInferenceEvidence(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	status, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "model.discovery", ProviderStatus: "429"}}}, errors.New("discovery failed"))
	if status != 0 || delay != 0 {
		t.Fatalf("discovery error changed paid route pace: status=%d delay=%s", status, delay)
	}
	if _, err := p.wait(context.Background(), key); err != nil {
		t.Fatal(err)
	}
}

func TestProviderPaceNamesServerCooldownWithoutClaimingRateLimit(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	status, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "anthropic.messages", ProviderStatus: "503"}}}, errors.New("observed HTTP 503"))
	if status != 503 || delay != time.Second {
		t.Fatalf("server cooldown: status=%d delay=%s", status, delay)
	}
	p.mu.Lock()
	state := p.routes[key]
	p.mu.Unlock()
	if state.lastStatus != status || state.lastCause != "server_error" {
		t.Fatalf("server cooldown mislabeled: %+v", state)
	}
}

func TestProviderPaceHonorsServerRetryAfter(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	hint := int64(60_000)
	status, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: "503", RetryAfterMS: &hint}}}, errors.New("observed HTTP 503"))
	if status != 503 || delay < time.Minute {
		t.Fatalf("503 Retry-After floor was lost: status=%d delay=%s", status, delay)
	}
	p.mu.Lock()
	remaining := time.Until(p.routes[key].blockedUntil)
	confirmed := p.routes[key].confirmedRateLimit
	p.mu.Unlock()
	if remaining < 59*time.Second || confirmed {
		t.Fatalf("next send did not honor server Retry-After: remaining=%s confirmed=%v", remaining, confirmed)
	}
}

// TestProviderPaceAllowsConcurrentRequestsOnSameAccount protects the project lead's
// 2026-09-24 ruling removing the one-request-per-account single-flight lock:
// a parent agent streaming a long response must not starve its own child (or
// a second chat, heartbeat, DAG worker) on the same account into account_busy.
func TestProviderPaceAllowsConcurrentRequestsOnSameAccount(t *testing.T) {
	p := newProviderPacer(0)
	a := &Authority{requestPacer: p, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	key := seam.BindingCoordinate{AccountID: "account-a", RouteInstanceID: "route-1"}
	entered := make(chan struct{}, 2)
	gate := make(chan struct{})
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		entered <- struct{}{}
		<-gate
		return seam.DispatchOutcome{}, nil
	}}
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			_, err := a.dispatchWithUsage(context.Background(), &dispatchJob{op: &opState{}}, adapter, seam.DispatchRequest{Binding: key}, nil)
			done <- err
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			close(gate)
			t.Fatalf("only %d of 2 same-account requests reached the provider while the other was in flight", i)
		}
	}
	close(gate)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent same-account request failed: %v", err)
		}
	}
}

func TestProviderPaceCancelledQueueReleasesWaiter(t *testing.T) {
	// Start spacing (not an in-flight hold) is what queues the second waiter.
	p := newProviderPacer(10 * time.Second)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	if _, err := p.wait(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { _, resultErr := p.wait(ctx, key); result <- resultErr }()
	deadline := time.After(time.Second)
	for {
		p.mu.Lock()
		queued := p.accounts[key.accountID].waiters
		p.mu.Unlock()
		if queued == 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("waiter did not queue")
		case <-time.After(time.Millisecond):
		}
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	p.mu.Lock()
	queued := p.accounts[key.accountID].waiters
	p.mu.Unlock()
	if queued != 0 {
		t.Fatalf("cancelled waiter retained queue depth %d", queued)
	}
}

func TestProviderPaceLongCooldownWaitsUntilCancelledBeforeDispatch(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-long-wait", routeID: "route-long-wait"}
	p.routes[key] = providerPaceState{blockedUntil: time.Now().Add(time.Minute), lastStatus: 429,
		confirmedRateLimit: true, lastCause: "qualified_temporary_rate_limit",
		blockedStatus: 429, blockedCause: "qualified_temporary_rate_limit"}
	handler := &paceRecordHandler{records: make(chan slog.Record, 4)}
	a := &Authority{requestPacer: p, log: slog.New(handler)}
	adapter := &fakeAdapter{behavior: func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		return seam.DispatchOutcome{}, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct {
		outcome seam.DispatchOutcome
		err     error
	}, 1)
	go func() {
		outcome, err := a.dispatchWithUsage(ctx, &dispatchJob{op: &opState{operationID: "long-wait-op"}}, adapter,
			seam.DispatchRequest{Binding: seam.BindingCoordinate{AccountID: key.accountID, RouteInstanceID: key.routeID}}, nil)
		done <- struct {
			outcome seam.DispatchOutcome
			err     error
		}{outcome, err}
	}()
	select {
	case record := <-handler.records:
		if record.Message != "message: provider route cooldown wait" || record.Level != slog.LevelInfo {
			t.Fatalf("unexpected first pacing diagnostic: %s %q", record.Level, record.Message)
		}
	case <-time.After(time.Second):
		cancel()
		t.Fatal("long cooldown did not emit its queued transition")
	}
	p.mu.Lock()
	depth := p.accounts[key.accountID].waiters
	p.mu.Unlock()
	if depth != 1 {
		cancel()
		t.Fatalf("queued transition has waiter depth %d, want 1", depth)
	}
	if wait := p.activeWait("long-wait-op"); wait == nil || wait.Reason != seam.ProviderWaitCooldown || wait.ProviderStatus != 429 ||
		wait.ProviderCause != "qualified_temporary_rate_limit" || time.Until(wait.Until) < 50*time.Second {
		cancel()
		t.Fatalf("cooldown wait not published for active work: %+v", wait) // the UI's cause and resume time
	}
	select {
	case result := <-done:
		cancel()
		t.Fatalf("60s cooldown returned before cancellation: outcome=%+v err=%v", result.outcome, result.err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	result := <-done
	var typed seam.TypedError
	if !errors.As(result.err, &typed) || typed.Code != seam.CodeCancelled {
		t.Fatalf("cancelled pacing did not settle as cancellation: %v", result.err)
	}
	if result.outcome.Started == nil || *result.outcome.Started || adapter.callCount() != 0 {
		t.Fatalf("cancelled pacing reached adapter: started=%v calls=%d", result.outcome.Started, adapter.callCount())
	}
	p.mu.Lock()
	depth = p.accounts[key.accountID].waiters
	p.mu.Unlock()
	if wait := p.activeWait("long-wait-op"); depth != 0 || wait != nil {
		t.Fatalf("cancelled waiter retained queue depth %d / published wait %+v", depth, wait)
	}
}

type paceRecordHandler struct{ records chan slog.Record }

func (h *paceRecordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *paceRecordHandler) Handle(_ context.Context, record slog.Record) error {
	h.records <- record.Clone()
	return nil
}
func (h *paceRecordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *paceRecordHandler) WithGroup(string) slog.Handler      { return h }
