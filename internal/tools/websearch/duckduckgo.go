package websearch

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const duckDuckGoPage = "https://html.duckduckgo.com/html/"

// DuckDuckGoReader is the expression a PageLoader runs in the loaded page.
//
//go:embed duckduckgo.js
var DuckDuckGoReader string

// PageLoader loads rawURL in the headless fetch browser, under the calling
// agent's site rules, and returns DuckDuckGoReader's value as JSON text and the
// address of the document it was read from.
type PageLoader func(ctx context.Context, callID, rawURL string) (address, text string, err error)

func (cfg handlerConfig) fallsBack() bool { return cfg.fallback != nil && cfg.fallback() }

// searchDuckDuckGo answers a search Brave could not. A failure keeps Brave's
// code and states both causes; DuckDuckGo's own code, and a site rule's policy
// hold, are fields of their own.
func (cfg handlerConfig) searchDuckDuckGo(ctx context.Context, callID string, p params, code, reason, retry string) (tools.ToolResult, error) {
	start := time.Now()
	results, err := duckDuckGoResults(ctx, cfg.loadPage, callID, p.Query, p.Count)
	if err != nil && ctx.Err() != nil {
		cancelled, message, _ := classifyFailure(ctx.Err())
		slog.InfoContext(ctx, "web search finished", "module", "tools.web_search", "tool_call_id", callID, "provider", "duckduckgo",
			"duration_ms", time.Since(start).Milliseconds(), "code", cancelled)
		return failure(cancelled, message)
	}
	if err != nil {
		reply := errorReply{Code: code}
		cause := err.Error()
		var refusal interface {
			Refusal() (code, causeType, message string)
		}
		if errors.As(err, &refusal) {
			reply.FallbackCode, reply.CauseType, cause = refusal.Refusal()
		}
		slog.WarnContext(ctx, "web search failed on Brave and DuckDuckGo", "module", "tools.web_search", "tool_call_id", callID,
			"effect", "the agent got no search results", "cause", reason, "code", code, "duckduckgo_cause", cause,
			"duckduckgo_code", reply.FallbackCode, "cause_type", reply.CauseType,
			"duration_ms", time.Since(start).Milliseconds())
		if retry != "" {
			reason += " " + retry
		}
		reply.Message = reason + " DuckDuckGo gave no results either: " + strings.TrimSuffix(cause, ".") + "."
		return refuse(reply)
	}
	slog.WarnContext(ctx, "web search used DuckDuckGo because Brave could not answer", "module", "tools.web_search", "tool_call_id", callID,
		"effect", "the results come from DuckDuckGo", "cause", reason, "code", code, "result_count", len(results),
		"duration_ms", time.Since(start).Milliseconds())
	return framed(ctx, p.Query, "duckduckgo", reason, results)
}

// duckDuckGoResults turns a query into results. DuckDuckGo's own "no results"
// page is an empty list; a page without results or that notice is an error.
func duckDuckGoResults(ctx context.Context, load PageLoader, callID, query string, count int) ([]Result, error) {
	if load == nil {
		return nil, errors.New("the browser that reads its page is not running")
	}
	address, raw, err := load(ctx, callID, duckDuckGoPage+"?"+url.Values{"q": {query}}.Encode())
	if err != nil {
		return nil, err
	}
	if at, err := url.Parse(address); err != nil || at.Scheme != "https" || at.Host != "html.duckduckgo.com" || at.Path != "/html/" {
		return nil, errors.New("DuckDuckGo showed another page instead of its results")
	}
	var page struct {
		braveResults
		None      bool `json:"none"`
		Challenge bool `json:"challenge"`
	}
	if err := json.Unmarshal([]byte(raw), &page); err != nil {
		return nil, errors.New("its page could not be read")
	}
	if page.Challenge {
		return nil, errors.New("it asked for a check that a person is searching")
	}
	for i := range page.Results {
		page.Results[i].URL = duckDuckGoTarget(page.Results[i].URL)
	}
	results := resultsFrom(braveResponse{Web: page.braveResults}, count)
	if len(results) == 0 && !page.None {
		return nil, errors.New("its page showed no results Gormlin could read")
	}
	return results, nil
}

// duckDuckGoTarget returns the page a result link leads to. DuckDuckGo wraps
// it as //duckduckgo.com/l/?uddg=<url>. An ad's target is DuckDuckGo's own
// y.js counter; it returns "", which the shared URL check drops.
func duckDuckGoTarget(href string) string {
	target := href
	if link, err := url.Parse(href); err == nil && link.Hostname() == "duckduckgo.com" && link.Path == "/l/" {
		target = link.Query().Get("uddg")
	}
	if link, err := url.Parse(target); err == nil && link.Hostname() == "duckduckgo.com" && link.Path == "/y.js" {
		return ""
	}
	return target
}
