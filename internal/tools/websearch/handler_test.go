package websearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func searchContext() context.Context {
	return tools.WithOrigin(context.Background(), tools.Origin{Kind: "local-gui", ID: "test"})
}

func TestSearchUsesBraveAndBoundsResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/res/v1/web/search" || r.URL.Query().Get("q") != "Go tools" || r.URL.Query().Get("count") != "2" || r.Header.Get("X-Subscription-Token") != "test-secret" {
			t.Errorf("incorrect Brave request path, query, count, or credential")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"<strong>Go</strong> &amp; tools","url":"https://example.com/a","description":"Useful\n  result"},{"title":"bad","url":"javascript:alert(1)","description":"skip"},{"title":"Two","url":"https://example.com/b","description":"Second"}]}}`))
	}))
	defer server.Close()
	h := handler(tools.AllowAllLocal{}, handlerConfig{client: server.Client(), endpoint: server.URL + "/res/v1/web/search", key: func() string { return "test-secret" }, gate: &rateGate{}})
	result, err := h(searchContext(), tools.ToolCall{ID: "call-1", Name: ToolName, Arguments: json.RawMessage(`{"query":" Go tools ","count":2}`)})
	if err != nil || result.IsError {
		t.Fatalf("search failed: result=%+v err=%v", result, err)
	}
	var reply successReply
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Provider != "brave" || !reply.Untrusted || reply.Count != 2 || len(reply.Results) != 2 || reply.Results[0].Title != "Go & tools" || reply.Results[1].Title != "Two" {
		t.Fatalf("unexpected bounded result: %+v", reply)
	}
	if strings.Contains(result.Content, "test-secret") || strings.Contains(result.Content, "javascript:") {
		t.Fatal("result leaked credential or invalid URL")
	}
}

func TestSearchMissingKeyAndRateLimitAreTyped(t *testing.T) {
	called := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.Header().Set("X-RateLimit-Reset", "60, 0")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"private":"provider body must not appear"}`))
	}))
	defer server.Close()
	args := json.RawMessage(`{"query":"test"}`)
	missing := handler(tools.AllowAllLocal{}, handlerConfig{client: server.Client(), endpoint: server.URL, key: func() string { return "" }, gate: &rateGate{}})
	result, err := missing(searchContext(), tools.ToolCall{ID: "missing", Arguments: args})
	if err != nil || !result.IsError || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-CREDENTIAL"`) || called != 0 {
		t.Fatalf("missing key not refused before request: %+v %v", result, err)
	}
	limited := handler(tools.AllowAllLocal{}, handlerConfig{client: server.Client(), endpoint: server.URL, key: func() string { return "secret" }, gate: &rateGate{}})
	result, err = limited(searchContext(), tools.ToolCall{ID: "limited", Arguments: args})
	if err != nil || !result.IsError || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-RATE-LIMIT"`) || strings.Contains(result.Content, "private") || called != 1 {
		t.Fatalf("rate limit not handled cleanly: %+v %v", result, err)
	}
	result, err = limited(searchContext(), tools.ToolCall{ID: "held", Arguments: args})
	if err != nil || !result.IsError || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-RATE-LIMIT"`) || called != 1 {
		t.Fatalf("Brave X-RateLimit-Reset did not pause the shared gate: %+v %v calls=%d", result, err, called)
	}
}

func TestSearchQueueLimitDoesNotSend(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer server.Close()
	gate := &rateGate{next: time.Now().Add(16 * time.Second)}
	h := handler(tools.AllowAllLocal{}, handlerConfig{client: server.Client(), endpoint: server.URL, key: func() string { return "secret" }, gate: gate})
	result, err := h(searchContext(), tools.ToolCall{ID: "queue", Arguments: json.RawMessage(`{"query":"test"}`)})
	if err != nil || !result.IsError || !strings.Contains(result.Content, `"code":"ERR-WEB-SEARCH-RATE-LIMIT"`) || called {
		t.Fatalf("queue limit did not refuse before sending: %+v %v", result, err)
	}
}

func TestRateGateSpacesReservations(t *testing.T) {
	gate := &rateGate{}
	if _, err := gate.wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	queued, err := gate.wait(context.Background())
	if err != nil || queued < 900*time.Millisecond || time.Since(started) < 900*time.Millisecond {
		t.Fatalf("second request was not spaced: queued=%v elapsed=%v err=%v", queued, time.Since(started), err)
	}
}

func TestSearchDoesNotForwardCredentialOnRedirect(t *testing.T) {
	forwarded, visited := false, false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visited = true
		forwarded = r.Header.Get("X-Subscription-Token") != ""
	}))
	defer target.Close()
	initial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer initial.Close()
	h := handler(tools.AllowAllLocal{}, handlerConfig{client: initial.Client(), endpoint: initial.URL, key: func() string { return "secret" }, gate: &rateGate{}})
	result, err := h(searchContext(), tools.ToolCall{ID: "redirect", Arguments: json.RawMessage(`{"query":"test"}`)})
	if err != nil || !result.IsError || visited || forwarded {
		t.Fatalf("redirect followed or credential forwarded: %+v %v", result, err)
	}
}
