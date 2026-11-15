package gemini

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"
)

const providerErrorLimit = 64 << 10

// HTTPError is a Gemini rejection with the facts Google put in its error
// envelope. Message is Google's sanitized one-line reason (never transcript
// text, never a credential); the other fields are closed tokens.
type HTTPError struct {
	Code int
	// InBand distinguishes an envelope code from the actual HTTP 200 response.
	InBand bool
	// GoogleStatus is the RPC status name, e.g. INVALID_ARGUMENT or
	// RESOURCE_EXHAUSTED.
	GoogleStatus string
	// Reason is the google.rpc.ErrorInfo reason, e.g. API_KEY_INVALID or
	// SERVICE_DISABLED.
	Reason string
	// QuotaID and QuotaMetric name the violated quota on a 429, e.g.
	// GenerateRequestsPerDayPerProjectPerModel-FreeTier.
	QuotaID     string
	QuotaMetric string
	// RetryDelayMS is google.rpc.RetryInfo.retryDelay, when Google sent one.
	RetryDelayMS *int64
	Message      string
}

func (e *HTTPError) Error() string {
	out := "gemini: HTTP " + strconv.Itoa(e.Code)
	if e.InBand {
		out = "gemini: " + httpLabel(e)
		return out
	}
	if e.GoogleStatus != "" {
		out += " " + e.GoogleStatus
	}
	if e.Reason != "" {
		out += " (" + e.Reason + ")"
	}
	return out
}

func (e *HTTPError) Status() int {
	if e.InBand {
		return 200
	}
	return e.Code
}

// googleError is google.rpc.Status as the Generative Language API returns it.
type googleError struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Status  string            `json:"status"`
	Details []json.RawMessage `json:"details"`
}

type googleDetail struct {
	Type       string `json:"@type"`
	Reason     string `json:"reason"`
	RetryDelay string `json:"retryDelay"`
	Violations []struct {
		QuotaID     string `json:"quotaId"`
		QuotaMetric string `json:"quotaMetric"`
	} `json:"violations"`
}

// readHTTPError reads a bounded error body. A body Google did not shape as an
// error envelope still yields the HTTP status, never the raw bytes.
func readHTTPError(status int, body io.Reader) *HTTPError {
	raw, err := io.ReadAll(io.LimitReader(body, providerErrorLimit+1))
	e := &HTTPError{Code: status}
	if err != nil || len(raw) > providerErrorLimit {
		return e
	}
	raw = bytes.TrimSpace(raw)
	var envelope struct {
		Error *googleError `json:"error"`
	}
	if len(raw) > 0 && raw[0] == '[' {
		// streamGenerateContent can wrap its error envelope in an array.
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return e
		}
		raw = list[0]
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Error == nil {
		return e
	}
	applyGoogleError(e, *envelope.Error)
	return e
}

// parseStreamError reads the error object Google may place inside a 200
// stream chunk.
func parseStreamError(raw json.RawMessage) *HTTPError {
	var g googleError
	e := &HTTPError{InBand: true}
	if json.Unmarshal(raw, &g) != nil {
		return e
	}
	applyGoogleError(e, g)
	e.Code = 0
	if g.Code >= 400 && g.Code <= 599 {
		e.Code = g.Code
	}
	return e
}

func applyGoogleError(e *HTTPError, g googleError) {
	e.GoogleStatus = enumToken(g.Status)
	e.Message = sanitizeProviderText(g.Message)
	for _, raw := range g.Details {
		var d googleDetail
		if json.Unmarshal(raw, &d) != nil {
			continue
		}
		switch {
		case strings.HasSuffix(d.Type, "google.rpc.ErrorInfo"):
			if reason := enumToken(d.Reason); reason != "" && e.Reason == "" {
				e.Reason = reason
			}
		case strings.HasSuffix(d.Type, "google.rpc.RetryInfo"):
			if delay, err := time.ParseDuration(strings.TrimSpace(d.RetryDelay)); err == nil && delay >= 0 && delay <= 24*time.Hour {
				ms := delay.Milliseconds()
				e.RetryDelayMS = &ms
			}
		case strings.HasSuffix(d.Type, "google.rpc.QuotaFailure"):
			for _, v := range d.Violations {
				if e.QuotaID == "" {
					e.QuotaID, e.QuotaMetric = quotaToken(v.QuotaID), quotaToken(v.QuotaMetric)
				}
			}
		}
	}
}

// quotaWindow reads the window out of Google's quota id. Google names quotas
// GenerateRequestsPerMinutePerProjectPerModel-FreeTier and the like; the window
// decides whether waiting a minute or until tomorrow clears the hold.
func (e *HTTPError) quotaWindow() string {
	id := strings.ToLower(e.QuotaID)
	switch {
	case strings.Contains(id, "perday"):
		return "day"
	case strings.Contains(id, "perminute"), strings.Contains(id, "persecond"):
		return "minute"
	}
	return ""
}

func (e *HTTPError) freeTier() bool {
	return strings.Contains(strings.ToLower(e.QuotaID), "freetier") || strings.Contains(strings.ToLower(e.QuotaMetric), "free_tier")
}
