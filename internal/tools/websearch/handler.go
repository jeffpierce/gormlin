package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

const maxArgumentBytes = 4096

type params struct {
	Query string `json:"query"`
	Count int    `json:"count"`
}

type errorReply struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// When DuckDuckGo was asked too: its own code, and policy-hold when a site rule refused it.
	FallbackCode string `json:"fallback_code,omitempty"`
	CauseType    string `json:"cause_type,omitempty"`
}

type successReply struct {
	Query         string   `json:"query"`
	Count         int      `json:"count"`
	SecurityFrame string   `json:"security_frame"`
	Begin         string   `json:"begin_untrusted_content"`
	Results       []Result `json:"results"`
	End           string   `json:"end_untrusted_content"`
	Provider      string   `json:"provider"`
	Fallback      string   `json:"fallback_reason,omitempty"` // why Brave did not answer
	Untrusted     bool     `json:"untrusted_data"`
}

type handlerConfig struct {
	client   *http.Client
	endpoint string
	key      func() string
	gate     *rateGate
	fallback func() bool // nil or false: Brave only
	loadPage PageLoader
}

// Handler serves web_search. configuredKey returns the key saved in Admin >
// Integrations ("" when none); when it is empty the BRAVE_API_KEY environment
// variable is the other source (hostBraveKey). When fallback reports true and
// Brave cannot answer, DuckDuckGo's page is read through loadPage; a nil
// loadPage means the browser is not running.
func Handler(policy tools.Policy, configuredKey func() string, fallback func() bool, loadPage PageLoader) tools.RichHandler {
	return handler(policy, handlerConfig{key: func() string {
		if key := strings.TrimSpace(configuredKey()); key != "" {
			return key
		}
		return hostBraveKey()
	}, fallback: fallback, loadPage: loadPage})
}

func handler(policy tools.Policy, cfg handlerConfig) tools.RichHandler {
	if cfg.client == nil {
		cfg.client = &http.Client{Timeout: 10 * time.Second}
	}
	// Never forward the subscription header to a redirected destination.
	// Brave's fixed endpoint should not redirect during normal operation.
	client := *cfg.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cfg.client = &client
	if cfg.endpoint == "" {
		cfg.endpoint = braveEndpoint
	}
	if cfg.key == nil {
		cfg.key = hostBraveKey
	}
	if cfg.gate == nil {
		cfg.gate = &sharedGate
	}
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		p, err := parseParams(call.Arguments)
		if err != nil {
			return failure("ERR-WEB-SEARCH-INVALID", err.Error())
		}
		key := strings.TrimSpace(cfg.key())
		if key == "" {
			if cfg.fallsBack() {
				return cfg.searchDuckDuckGo(ctx, call.ID, p, "ERR-WEB-SEARCH-CREDENTIAL", "No Brave API key is saved.", "")
			}
			return failure("ERR-WEB-SEARCH-CREDENTIAL", "Web search is unavailable: no Brave API key is saved (Admin > Integrations) and BRAVE_API_KEY is not set.")
		}
		start := time.Now()
		reply, status, queued, attempts, err := searchWithRetry(ctx, cfg, call.ID, key, p.Query, p.Count)
		if err != nil {
			if errors.Is(err, errQueueFull) {
				slog.InfoContext(ctx, "web search finished", "module", "tools.web_search", "tool_call_id", call.ID, "attempts", attempts, "queued_ms", queued.Milliseconds(), "duration_ms", time.Since(start).Milliseconds(), "code", "ERR-WEB-SEARCH-RATE-LIMIT")
				return failure("ERR-WEB-SEARCH-RATE-LIMIT", "Web search queue is full; try again shortly.")
			}
			code, message, retry := classifyFailure(err)
			slog.InfoContext(ctx, "web search finished", "module", "tools.web_search", "tool_call_id", call.ID, "attempts", attempts, "status", status, "queued_ms", queued.Milliseconds(), "duration_ms", time.Since(start).Milliseconds(), "code", code)
			if code != "ERR-WEB-SEARCH-CANCELLED" && cfg.fallsBack() {
				return cfg.searchDuckDuckGo(ctx, call.ID, p, code, message, retry)
			}
			if retry != "" {
				message += " " + retry
			}
			if code == "ERR-WEB-SEARCH-QUOTA" {
				message += " You can still use the browser tool's fetch_page on a search engine's results page."
			}
			return failure(code, message)
		}
		results := resultsFrom(reply, p.Count)
		slog.InfoContext(ctx, "web search finished", "module", "tools.web_search", "tool_call_id", call.ID, "attempts", attempts, "status", status, "queued_ms", queued.Milliseconds(), "duration_ms", time.Since(start).Milliseconds(), "result_count", len(results))
		return framed(ctx, p.Query, "brave", "", results)
	}
}

// framed sanitizes the results and returns them inside the untrusted frame.
func framed(ctx context.Context, query, provider, fallback string, results []Result) (tools.ToolResult, error) {
	var counts untrustedcontent.Counts
	for i := range results {
		title, count := untrustedcontent.Sanitize(results[i].Title)
		results[i].Title = title
		counts.Add(count)
		url, count := untrustedcontent.Sanitize(results[i].URL)
		results[i].URL = url
		counts.Add(count)
		snippet, count := untrustedcontent.Sanitize(results[i].Snippet)
		results[i].Snippet = snippet
		counts.Add(count)
	}
	frame, err := untrustedcontent.Markers("web_search."+provider, counts)
	if err != nil {
		execution := tools.ExecutionContextFrom(ctx)
		slog.ErrorContext(ctx, "web search results withheld", "module", "tools.web_search",
			"effect", "the agent got no search results",
			"operation_id", execution.OperationID, "decision", "withhold", "cause", "untrusted_frame_unavailable", "receipt", true)
		return failure("ERR-WEB-SEARCH-FRAME", "Web search results could not be safely framed, so Gormlin withheld them.")
	}
	execution := tools.ExecutionContextFrom(ctx)
	untrustedcontent.Receipt(ctx, "tools.web_search", string(execution.OperationID), "web_search."+provider, "frame", "provider search results are untrusted", frame)
	return tools.JSONResult(successReply{Query: query, Count: len(results), SecurityFrame: frame.Header,
		Begin: frame.Begin, Results: results, End: frame.End, Provider: provider, Fallback: fallback, Untrusted: true})
}

func parseParams(raw json.RawMessage) (params, error) {
	var p params
	if len(raw) > maxArgumentBytes {
		return p, errors.New("Web search arguments exceed 4 KiB.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return p, errors.New("Web search arguments must contain a query and optional count.")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return p, errors.New("Web search arguments contain trailing data.")
	}
	p.Query = strings.TrimSpace(p.Query)
	if p.Query == "" || utf8.RuneCountInString(p.Query) > 512 || len(p.Query) > 2048 {
		return p, errors.New("Search query must be 1 to 512 characters.")
	}
	if p.Count == 0 {
		p.Count = 6
	}
	if p.Count < 0 {
		return p, errors.New("Result count must be positive.")
	}
	if p.Count > 10 {
		p.Count = 10
	}
	return p, nil
}

// classifyFailure returns the error code, why Brave failed and, when known,
// when Brave can answer again.
func classifyFailure(err error) (code, message, retry string) {
	var provider braveFailure
	if errors.As(err, &provider) {
		switch provider.code {
		case "ERR-WEB-SEARCH-CREDENTIAL":
			return provider.code, "Brave rejected the API credential or subscription.", ""
		case "ERR-WEB-SEARCH-QUOTA":
			return provider.code, provider.quotaMessage, provider.quotaRetry
		case "ERR-WEB-SEARCH-RATE-LIMIT":
			return provider.code, "Brave is limiting searches.", "Try again shortly."
		default:
			return provider.code, "Brave search is unavailable (HTTP status " + http.StatusText(provider.status) + ").", ""
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "ERR-WEB-SEARCH-CANCELLED", "Web search was cancelled or timed out.", ""
	}
	return "ERR-WEB-SEARCH-PROVIDER", "Brave search could not return a valid response.", ""
}

func failure(code, message string) (tools.ToolResult, error) {
	return refuse(errorReply{Code: code, Message: message})
}

func refuse(reply errorReply) (tools.ToolResult, error) {
	result, err := tools.JSONResult(reply)
	result.IsError = true
	return result, err
}
