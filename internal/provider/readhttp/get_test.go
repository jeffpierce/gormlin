package readhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func getRequest(t *testing.T, ctx context.Context, address string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestTransientGetRetriesThenReturnsBody(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"models":[]}`)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.transient")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || calls.Load() != 2 || string(body) != `{"models":[]}` {
		t.Fatalf("transient GET did not recover: status=%d calls=%d body=%q", resp.StatusCode, calls.Load(), body)
	}
}

func TestTransientGetStopsAfterThreeAttempts(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.exhausted")
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable || calls.Load() != maxAttempts {
		t.Fatalf("GET retry bound failed: resp=%+v err=%v calls=%d", resp, err, calls.Load())
	}
	resp.Body.Close()
}

func TestCredentialRejectionIsNeverRetried(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.credential")
	if err != nil || resp.StatusCode != http.StatusUnauthorized || calls.Load() != 1 {
		t.Fatalf("401 was retried: resp=%+v err=%v calls=%d", resp, err, calls.Load())
	}
	resp.Body.Close()
}

func TestRetryAfterPausesRouteBeyondCallBudget(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.cooldown")
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first 429 was not returned: resp=%+v err=%v", resp, err)
	}
	resp.Body.Close()
	_, err = Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.cooldown")
	if !errors.Is(err, ErrCoolingDown) || calls.Load() != 1 {
		t.Fatalf("route ignored Retry-After: err=%v calls=%d", err, calls.Load())
	}
}

func TestServerRetryAfterPausesReadOrigin(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.server_cooldown")
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable || calls.Load() != 1 {
		t.Fatalf("503 with Retry-After was retried inside call budget: resp=%+v err=%v calls=%d", resp, err, calls.Load())
	}
	resp.Body.Close()
	_, err = Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.server_cooldown")
	if !errors.Is(err, ErrCoolingDown) || calls.Load() != 1 {
		t.Fatalf("503 Retry-After did not hold the next read: err=%v calls=%d", err, calls.Load())
	}
}

func TestRetryAfterPausesOtherReadLabelsOnSameOrigin(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL+"/api/tags"), "ollama.models")
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("first read did not report 429: resp=%+v err=%v", resp, err)
	}
	resp.Body.Close()
	_, err = Do(server.Client(), getRequest(t, context.Background(), server.URL+"/api/status"), "ollama.status")
	if !errors.Is(err, ErrCoolingDown) || calls.Load() != 1 {
		t.Fatalf("same service escaped cooldown: err=%v calls=%d", err, calls.Load())
	}
}

func TestDifferentReadOriginsRemainIndependent(t *testing.T) {
	limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer limited.Close()
	var otherCalls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	resp, err := Do(limited.Client(), getRequest(t, context.Background(), limited.URL), "ollama.models")
	if err != nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("limited origin did not report 429: resp=%+v err=%v", resp, err)
	}
	resp.Body.Close()
	resp, err = Do(other.Client(), getRequest(t, context.Background(), other.URL), "ollama.models")
	if err != nil || resp.StatusCode != http.StatusOK || otherCalls.Load() != 1 {
		t.Fatalf("other origin inherited cooldown: resp=%+v err=%v calls=%d", resp, err, otherCalls.Load())
	}
	resp.Body.Close()
}

func TestRetryAfterSetsFloorForSameGet(t *testing.T) {
	var calls atomic.Int32
	var first, second time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			first = time.Now()
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		second = time.Now()
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.retry_after")
	if err != nil || resp.StatusCode != http.StatusOK || calls.Load() != 2 || second.Sub(first) < 900*time.Millisecond {
		t.Fatalf("GET ignored Retry-After floor: resp=%+v err=%v calls=%d gap=%v", resp, err, calls.Load(), second.Sub(first))
	}
	resp.Body.Close()
}

func TestSameRouteGetsArePaced(t *testing.T) {
	var first, second time.Time
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			first = time.Now()
		} else {
			second = time.Now()
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	for i := 0; i < 2; i++ {
		resp, err := Do(server.Client(), getRequest(t, context.Background(), server.URL), "test.paced")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	if gap := second.Sub(first); calls.Load() != 2 || gap < 200*time.Millisecond {
		t.Fatalf("same-route GETs were not paced: calls=%d gap=%v", calls.Load(), gap)
	}
}

func TestCancellationStopsRetry(t *testing.T) {
	first := make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(first)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-first
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := Do(server.Client(), getRequest(t, ctx, server.URL), "test.cancel")
	if !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("cancelled GET retried: err=%v calls=%d", err, calls.Load())
	}
}

func TestPostIsRejectedBeforeNetwork(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	req, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader(`{"model":"paid"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Do(server.Client(), req, "test.post")
	if !errors.Is(err, ErrNotReadOnly) || calls.Load() != 0 {
		t.Fatalf("POST entered read retry pipe: err=%v calls=%d", err, calls.Load())
	}
}

func TestGetDoesNotForwardCredentialOnRedirect(t *testing.T) {
	var targetCalls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls.Add(1)
	}))
	defer target.Close()
	initial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer initial.Close()
	req := getRequest(t, context.Background(), initial.URL)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := Do(initial.Client(), req, "test.redirect")
	if err != nil || resp.StatusCode != http.StatusFound || targetCalls.Load() != 0 {
		t.Fatalf("redirect was followed: resp=%+v err=%v target_calls=%d", resp, err, targetCalls.Load())
	}
	resp.Body.Close()
}
