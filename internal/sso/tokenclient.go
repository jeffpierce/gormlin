package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const maxTokenResponseBytes = 1 << 20

// tokenResponse is the token endpoint's success body. Every field is a
// credential or bound to one; none is ever logged.
type tokenResponse struct {
	AccessToken  string      `json:"access_token"`
	TokenType    string      `json:"token_type"`
	ExpiresIn    json.Number `json:"expires_in"`
	RefreshToken string      `json:"refresh_token"`
	IDToken      string      `json:"id_token"`
}

// EndpointError is a failed token endpoint call. Its text is safe to log and
// show: the HTTP status, the OAuth error code and the provider's error number
// (Entra's AADSTSnnnnn), never error_description, which may name the user.
type EndpointError struct {
	Status    int    // 0 when the request never got a response
	Code      string // OAuth "error", e.g. invalid_grant
	Provider  string // e.g. AADSTS70008
	Transport string // the transport failure, when Status is 0
}

func (e *EndpointError) Error() string {
	if e.Status == 0 {
		return "token_endpoint_unreachable: " + e.Transport
	}
	text := fmt.Sprintf("token_endpoint_error: HTTP %d", e.Status)
	if e.Code != "" {
		text += " " + e.Code
	}
	if e.Provider != "" {
		text += " (" + e.Provider + ")"
	}
	return text
}

// Transient reports a failure worth retrying: no response, a 5xx or a 429.
func (e *EndpointError) Transient() bool {
	return e.Status == 0 || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

func isTransient(err error) bool {
	var endpoint *EndpointError
	return errors.As(err, &endpoint) && endpoint.Transient()
}

var providerErrorNumber = regexp.MustCompile(`\bAADSTS\d{4,6}\b`)

// postToken calls the token endpoint with a form body (RFC 6749 4.1.3, 6).
func postToken(ctx context.Context, client *http.Client, endpoint string, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, &EndpointError{Transport: transportCause(err)}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseBytes+1))
	if err != nil || len(body) > maxTokenResponseBytes {
		return tokenResponse{}, &EndpointError{Status: resp.StatusCode, Code: "unreadable_response"}
	}
	if resp.StatusCode != http.StatusOK {
		var oauth struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
			ErrorCodes  []int  `json:"error_codes"`
		}
		_ = json.Unmarshal(body, &oauth)
		e := &EndpointError{Status: resp.StatusCode, Code: safeCode(oauth.Error), Provider: providerErrorNumber.FindString(oauth.Description)}
		if e.Provider == "" && len(oauth.ErrorCodes) > 0 {
			e.Provider = fmt.Sprintf("AADSTS%d", oauth.ErrorCodes[0])
		}
		return tokenResponse{}, e
	}
	var tokens tokenResponse
	if json.Unmarshal(body, &tokens) != nil {
		return tokenResponse{}, &EndpointError{Status: resp.StatusCode, Code: "response_not_json"}
	}
	if tokens.AccessToken == "" || !strings.EqualFold(tokens.TokenType, "Bearer") {
		return tokenResponse{}, &EndpointError{Status: resp.StatusCode, Code: "response_without_bearer_access_token"}
	}
	return tokens, nil
}

// expiresAt turns expires_in into a time; an absent or invalid value is
// treated as one hour, Entra's documented default lifetime.
func (t tokenResponse) expiresAt(now time.Time) time.Time {
	if seconds, err := t.ExpiresIn.Int64(); err == nil && seconds > 0 && seconds < 7*24*3600 {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	return now.Add(time.Hour)
}

// safeCode keeps an OAuth error code only when it has the RFC 6749 shape.
func safeCode(code string) string {
	if len(code) > 64 {
		return "invalid_error_code"
	}
	for _, r := range code {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-') {
			return "invalid_error_code"
		}
	}
	return code
}

// transportCause names a transport failure without the request URL's query.
func transportCause(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return err.Error()
}
