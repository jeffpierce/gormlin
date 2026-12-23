package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	noHits    = `{"results":[],"none":true,"challenge":false}`
	challenge = `{"results":[],"none":false,"challenge":true}`
)

func readPage(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/duckduckgo_read.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

type fallbackRun struct {
	result tools.ToolResult
	reply  successReply
	brave  int
	loads  []string // addresses DuckDuckGo was asked for
	log    string
}

// runFallback runs one search. brave answers for Brave; page and loadErr for DuckDuckGo.
func runFallback(t *testing.T, ctx context.Context, on bool, key, args string, brave http.HandlerFunc, page string, loadErr error) fallbackRun {
	t.Helper()
	var out fallbackRun
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out.brave++
		brave(w, r)
	}))
	defer server.Close()
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer slog.SetDefault(previous)
	h := handler(tools.AllowAllLocal{}, handlerConfig{client: server.Client(), endpoint: server.URL, gate: &rateGate{},
		key: func() string { return key }, fallback: func() bool { return on },
		loadPage: func(_ context.Context, _, rawURL string) (string, string, error) {
			out.loads = append(out.loads, rawURL)
			return rawURL, page, loadErr
		}})
	result, err := h(ctx, tools.ToolCall{ID: "call", Name: ToolName, Arguments: json.RawMessage(args)})
	if err != nil {
		t.Fatal(err)
	}
	out.result, out.log = result, logged.String()
	_ = json.Unmarshal([]byte(result.Content), &out.reply)
	return out
}

func quotaUsedUp(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(`{"error":{"code":"QUOTA_LIMITED"}}`))
}

func TestFallbackOffStaysOnBrave(t *testing.T) {
	out := runFallback(t, searchContext(), false, "key", `{"query":"q"}`, quotaUsedUp, readPage(t), nil)
	if !out.result.IsError || len(out.loads) != 0 || !strings.Contains(out.result.Content, "ERR-WEB-SEARCH-QUOTA") || !strings.Contains(out.result.Content, "fetch_page") {
		t.Fatalf("loads=%v result=%s", out.loads, out.result.Content)
	}
}

func TestFallbackAnswersWhenBraveCannot(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	for _, tc := range []struct {
		name, key, reason string
		brave             http.HandlerFunc
		calls             int
	}{
		{"quota", "key", "Brave's monthly search quota is used up.", quotaUsedUp, 1},
		{"no key", "", "No Brave API key is saved.", quotaUsedUp, 0},
		{"rejected key", "key", "Brave rejected the API credential or subscription.", status(401), 1},
		{"rate limit after the retries", "key", "Brave is limiting searches.", status(429), maxSearchAttempts},
		{"unusable answer", "key", "Brave search could not return a valid response.", status(200), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := runFallback(t, searchContext(), true, tc.key, `{"query":"car insurance & more"}`, tc.brave, readPage(t), nil)
			if out.result.IsError || out.brave != tc.calls || len(out.loads) != 1 {
				t.Fatalf("brave=%d loads=%v result=%s", out.brave, out.loads, out.result.Content)
			}
			asked, err := url.Parse(out.loads[0])
			if err != nil || asked.Host != "html.duckduckgo.com" || asked.Query().Get("q") != "car insurance & more" {
				t.Fatalf("asked %q", out.loads[0])
			}
			if out.reply.Provider != "duckduckgo" || out.reply.Fallback != tc.reason || !out.reply.Untrusted || !strings.Contains(out.reply.SecurityFrame, "web_search.duckduckgo") {
				t.Fatalf("reply=%+v", out.reply)
			}
			want := []Result{
				{Title: "Car insurance & more", URL: "https://www.example.com/quotes?a=1&b=two%20words", Snippet: "Compare car <insurance> quotes."},
				{Title: "A link without the wrapper", URL: "https://plain.example/direct"},
			}
			if len(out.reply.Results) != 2 || out.reply.Results[0] != want[0] || out.reply.Results[1] != want[1] {
				t.Fatalf("results=%+v", out.reply.Results)
			}
			if strings.Count(out.log, "level=WARN") != 1 || !strings.Contains(out.log, "cause=\""+tc.reason) || !strings.Contains(out.log, "effect=\"the results come from DuckDuckGo\"") {
				t.Fatalf("log=%s", out.log)
			}
		})
	}
}

func TestFallbackCountAndNoHits(t *testing.T) {
	if out := runFallback(t, searchContext(), true, "", `{"query":"q","count":1}`, quotaUsedUp, readPage(t), nil); out.result.IsError || len(out.reply.Results) != 1 {
		t.Fatalf("count: %s", out.result.Content)
	}
	if out := runFallback(t, searchContext(), true, "", `{"query":"q"}`, quotaUsedUp, noHits, nil); out.result.IsError || out.reply.Count != 0 || out.reply.Provider != "duckduckgo" {
		t.Fatalf("no hits: %s", out.result.Content)
	}
}

func TestFallbackFailureStatesBothCauses(t *testing.T) {
	for name, tc := range map[string]struct {
		page, want string
		err        error
	}{
		"challenge":  {challenge, "a check that a person is searching", nil},
		"site rule":  {"", "Blocked by your site rules", errors.New("Blocked by your site rules: html.duckduckgo.com")},
		"other page": {`{"results":[],"none":false,"challenge":false}`, "no results Gormlin could read", nil},
		// An ad that lost its class is still not a result.
		"only an ad": {`{"results":[{"title":"Ad","url":"//duckduckgo.com/l/?uddg=https%3A%2F%2Fduckduckgo.com%2Fy.js%3Fad_domain%3Dx"}]}`, "no results Gormlin could read", nil},
	} {
		t.Run(name, func(t *testing.T) {
			out := runFallback(t, searchContext(), true, "key", `{"query":"q"}`, quotaUsedUp, tc.page, tc.err)
			var reply errorReply
			_ = json.Unmarshal([]byte(out.result.Content), &reply)
			if !out.result.IsError || reply.Code != "ERR-WEB-SEARCH-QUOTA" || !strings.Contains(reply.Message, "quota is used up") || !strings.Contains(reply.Message, tc.want) {
				t.Fatalf("result=%s", out.result.Content)
			}
			if strings.Count(out.log, "level=WARN") != 1 || !strings.Contains(out.log, "duckduckgo_cause=") {
				t.Fatalf("log=%s", out.log)
			}
		})
	}
}

func TestFallbackLeavesCancelledInvalidAndQueuedCallsAlone(t *testing.T) {
	ctx, cancel := context.WithCancel(searchContext())
	out := runFallback(t, ctx, true, "key", `{"query":"q"}`, func(http.ResponseWriter, *http.Request) { cancel() }, readPage(t), nil)
	if len(out.loads) != 0 || !strings.Contains(out.result.Content, "ERR-WEB-SEARCH-CANCELLED") {
		t.Fatalf("cancelled on Brave: loads=%v result=%s", out.loads, out.result.Content)
	}
	out = runFallback(t, ctx, true, "", `{"query":"q"}`, quotaUsedUp, "", context.Canceled)
	if !strings.Contains(out.result.Content, "ERR-WEB-SEARCH-CANCELLED") || strings.Contains(out.log, "level=WARN") {
		t.Fatalf("cancelled on DuckDuckGo: result=%s log=%s", out.result.Content, out.log)
	}
	out = runFallback(t, searchContext(), true, "", `{"query":""}`, quotaUsedUp, readPage(t), nil)
	if len(out.loads) != 0 || !strings.Contains(out.result.Content, "ERR-WEB-SEARCH-INVALID") {
		t.Fatalf("invalid: loads=%v result=%s", out.loads, out.result.Content)
	}
	// Brave's long pause fills the shared queue: the call stays a full queue.
	h := handler(tools.AllowAllLocal{}, handlerConfig{key: func() string { return "key" }, gate: fullGate(), fallback: func() bool { return true },
		loadPage: func(context.Context, string, string) (string, string, error) {
			t.Error("a full queue went to DuckDuckGo")
			return "", "", nil
		}})
	result, _ := h(searchContext(), tools.ToolCall{Arguments: json.RawMessage(`{"query":"q"}`)})
	if !strings.Contains(result.Content, "queue is full") {
		t.Fatalf("queue: %s", result.Content)
	}
}

func fullGate() *rateGate {
	gate := &rateGate{}
	gate.pauseFor(2 * maxQueueWait)
	return gate
}
