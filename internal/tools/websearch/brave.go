package websearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	braveEndpoint = "https://api.search.brave.com/res/v1/web/search"
	maxBodyBytes  = 1 << 20
)

type braveFailure struct {
	code         string
	status       int
	resetDelay   time.Duration
	quotaMessage string // what ran out
	quotaRetry   string // when Brave can answer again
}

func (e braveFailure) Error() string { return e.code }

type braveTransportFailure struct{}

func (braveTransportFailure) Error() string { return "Brave request could not be completed" }

// Reset windows are ordered: per second, monthly, then optionally organization.
func resetWindow(raw string, index int) time.Duration {
	windows := strings.SplitN(raw, ",", 3)
	if len(windows) <= index {
		return 0
	}
	seconds, err := strconv.ParseUint(strings.TrimSpace(windows[index]), 10, 32)
	if err != nil {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func braveLimit(response *http.Response) braveFailure {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	// A missing, malformed or truncated envelope falls back to the HTTP status.
	code := ""
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&envelope); err == nil {
		code = envelope.Error.Code
	}
	reset := response.Header.Get("X-RateLimit-Reset")
	failure := braveFailure{status: response.StatusCode, code: "ERR-WEB-SEARCH-QUOTA"}
	switch code {
	case "QUOTA_LIMITED":
		when := "at the start of next month"
		if delay := resetWindow(reset, 1); delay > 0 {
			when = "on " + time.Now().UTC().Add(delay).Format(time.DateOnly) + " UTC"
		}
		failure.quotaMessage = "Brave's monthly search quota is used up."
		failure.quotaRetry = "Retrying won't help until it resets " + when + "."
	case "CREDIT_EXHAUSTED":
		failure.quotaMessage = "Brave has too little prepaid credit."
		failure.quotaRetry = "Retrying won't help until the account is topped up."
	case "USAGE_LIMIT_EXCEEDED":
		failure.quotaMessage = "Brave reached the account owner's monthly limit."
		failure.quotaRetry = "Retrying won't help until it resets or the owner raises it."
	default:
		if code == "RATE_LIMITED" || response.StatusCode == http.StatusTooManyRequests {
			failure.code = "ERR-WEB-SEARCH-RATE-LIMIT"
			failure.resetDelay = resetWindow(reset, 0)
		} else {
			failure.quotaMessage = "Brave reported an account limit or billing problem."
			failure.quotaRetry = "Retrying won't help until the account's billing or limits change."
		}
	}
	return failure
}

// callBrave deliberately does not include the URL, query, credential, or
// provider response body in an error. HTTP clients can include URLs in their
// error strings, and provider bodies can echo private account information.
func callBrave(ctx context.Context, client *http.Client, endpoint, key, query string, count int) (braveResponse, int, error) {
	var empty braveResponse
	address, err := url.Parse(endpoint)
	if err != nil {
		return empty, 0, errors.New("invalid Brave endpoint")
	}
	values := address.Query()
	values.Set("q", query)
	values.Set("count", strconv.Itoa(count))
	address.RawQuery = values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return empty, 0, errors.New("could not prepare Brave request")
	}
	req.Header.Set("X-Subscription-Token", key)
	req.Header.Set("Accept", "application/json")
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return empty, 0, ctx.Err()
		}
		return empty, 0, braveTransportFailure{}
	}
	defer response.Body.Close()
	status := response.StatusCode
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return empty, status, braveFailure{code: "ERR-WEB-SEARCH-CREDENTIAL", status: status}
	case http.StatusTooManyRequests, http.StatusPaymentRequired:
		return empty, status, braveLimit(response)
	}
	if status < 200 || status >= 300 {
		return empty, status, braveFailure{code: "ERR-WEB-SEARCH-PROVIDER", status: status}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return empty, status, ctx.Err()
		}
		return empty, status, braveTransportFailure{}
	}
	if len(body) > maxBodyBytes {
		return empty, status, errors.New("Brave response exceeds size limit")
	}
	var parsed braveResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return empty, status, fmt.Errorf("Brave response is not valid JSON")
	}
	return parsed, status, nil
}
