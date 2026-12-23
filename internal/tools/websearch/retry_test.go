package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func retryHandler(server *httptest.Server) tools.RichHandler {
	return handler(tools.AllowAllLocal{}, handlerConfig{
		client: server.Client(), endpoint: server.URL, key: func() string { return "secret" }, gate: &rateGate{},
	})
}

func retryCall() tools.ToolCall {
	return tools.ToolCall{ID: "retry", Name: ToolName, Arguments: json.RawMessage(`{"query":"test"}`)}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestSearchRetriesServerFailureThroughSameGate(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		starts = append(starts, time.Now())
		attempt := len(starts)
		mu.Unlock()
		if attempt == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
	}))
	defer server.Close()
	result, err := retryHandler(server)(searchContext(), retryCall())
	if err != nil || result.IsError {
		t.Fatalf("search did not recover from 503: %+v %v", result, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 2 || starts[1].Sub(starts[0]) < 900*time.Millisecond {
		t.Fatalf("retry bypassed one-second gate: starts=%v", starts)
	}
}

func TestSearchHonorsFirstResetOn429(t *testing.T) {
	var starts []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		starts = append(starts, time.Now())
		if len(starts) == 1 {
			w.Header().Set("X-RateLimit-Reset", "2, 1419704, 3")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"RATE_LIMITED"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
	}))
	defer server.Close()
	result, err := retryHandler(server)(searchContext(), retryCall())
	if err != nil || result.IsError || len(starts) != 2 || starts[1].Sub(starts[0]) < 1900*time.Millisecond {
		t.Fatalf("429 X-RateLimit-Reset was not honored: result=%+v err=%v starts=%v", result, err, starts)
	}
}

func TestSearchRetriesTransportFailureWithoutLeakingIt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
	}))
	defer server.Close()
	requests := 0
	base := server.Client()
	client := *base
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return nil, errors.New("secret transport detail")
		}
		return base.Transport.RoundTrip(req)
	})
	h := handler(tools.AllowAllLocal{}, handlerConfig{
		client: &client, endpoint: server.URL, key: func() string { return "secret" }, gate: &rateGate{},
	})
	result, err := h(searchContext(), retryCall())
	if err != nil || result.IsError || requests != 2 || strings.Contains(result.Content, "secret transport detail") {
		t.Fatalf("transport retry failed: result=%+v err=%v requests=%d", result, err, requests)
	}
}

func TestSearchStopsAfterThreeTransientAttempts(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	result, err := retryHandler(server)(searchContext(), retryCall())
	if err != nil || !result.IsError || requests != maxSearchAttempts || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-PROVIDER"`) {
		t.Fatalf("transient GET attempts were not bounded: result=%+v err=%v requests=%d", result, err, requests)
	}
}

func TestSearchStopsRetryOnCancellation(t *testing.T) {
	first := make(chan struct{})
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
		if requests == 1 {
			close(first)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(searchContext())
	defer cancel()
	go func() {
		<-first
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	result, err := retryHandler(server)(ctx, retryCall())
	if err != nil || !result.IsError || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-CANCELLED"`) || requests != 1 {
		t.Fatalf("cancelled search retried: result=%+v err=%v requests=%d", result, err, requests)
	}
}

func TestSearchDoesNotRetryCredentialRejection(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	result, err := retryHandler(server)(searchContext(), retryCall())
	if err != nil || !result.IsError || requests != 1 || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-CREDENTIAL"`) {
		t.Fatalf("credential rejection was retried: result=%+v err=%v requests=%d", result, err, requests)
	}
}

func TestProviderPauseMovesAlreadyQueuedReservation(t *testing.T) {
	gate := &rateGate{next: time.Now().Add(500 * time.Millisecond)}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	done := make(chan error, 1)
	go func() { _, err := gate.wait(ctx); done <- err }()
	time.Sleep(50 * time.Millisecond)
	gate.pauseFor(1500 * time.Millisecond)
	if err := <-done; err != nil || time.Since(started) < 1400*time.Millisecond {
		t.Fatalf("queued request ignored later provider pause: elapsed=%v err=%v", time.Since(started), err)
	}
}
