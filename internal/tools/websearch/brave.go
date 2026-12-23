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
	code       string
	status     int
	retryAfter time.Duration
}

func (e braveFailure) Error() string { return e.code }

type braveTransportFailure struct{}

func (braveTransportFailure) Error() string { return "Brave request could not be completed" }

func retryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil && seconds > 0 {
		const maxDelay = time.Duration(1<<63 - 1)
		if seconds > int64(maxDelay/time.Second) {
			return maxDelay
		}
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(raw); err == nil && date.After(now) {
		return date.Sub(now)
	}
	return 0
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
	case http.StatusTooManyRequests:
		return empty, status, braveFailure{code: "ERR-WEB-SEARCH-RATE-LIMIT", status: status, retryAfter: retryAfter(response.Header.Get("Retry-After"), time.Now())}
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
