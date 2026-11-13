package compatinfo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxBody = 8 << 20

// Typed causes (onboardingkey.Error.Cause). The first three are the existing
// onboardingkey causes; the rest are specific to OpenAI-format hosts.
const (
	CauseCredentialRejected = "credential_rejected"
	CauseUnavailable        = "provider_unavailable"
	CauseInventoryInvalid   = "inventory_invalid"
	CauseInventoryTooLarge  = "inventory_too_large"
	CausePaymentRequired    = "payment_required"
	CauseRateLimited        = "rate_limited"
	CauseCredentialMissing  = "credential_unavailable"
	CauseCancelled          = "request_cancelled"
	CauseTimeout            = "request_timeout"
)

func typed(cause string, status int) *onboardingkey.Error {
	return &onboardingkey.Error{Cause: cause, HTTPStatus: status,
		Message: "OpenAI-format host information is unavailable (" + cause + ")."}
}

// statusError maps a non-2xx status to its typed cause; nil for 2xx.
func statusError(status int) error {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return typed(CauseCredentialRejected, status)
	case status == http.StatusPaymentRequired:
		return typed(CausePaymentRequired, status)
	case status == http.StatusTooManyRequests:
		return typed(CauseRateLimited, status)
	default:
		return typed(CauseUnavailable, status)
	}
}

// Cause names the failure for logs: the typed cause, or a context cause.
func Cause(err error) string {
	var t *onboardingkey.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &t):
		return t.Cause
	case errors.Is(err, context.Canceled):
		return CauseCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return CauseTimeout
	}
	return CauseUnavailable
}

func hostOf(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func applyCred(req *http.Request, cred seam.HTTPCredentialHandle) error {
	if cred == nil {
		return typed(CauseCredentialMissing, 0)
	}
	if err := cred.Apply(req); err != nil {
		return typed(CauseCredentialMissing, 0)
	}
	return nil
}

// get performs one bounded read-only GET under the shared per-origin pacing.
func get(ctx context.Context, client *http.Client, baseURL, path, route string, cred seam.HTTPCredentialHandle) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, nil, typed(CauseUnavailable, 0)
	}
	req.Header.Set("Accept", "application/json")
	if err := applyCred(req, cred); err != nil {
		return nil, nil, err
	}
	resp, err := readhttp.Do(client, req, route)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, typed(CauseUnavailable, 0)
	}
	defer resp.Body.Close()
	if err := statusError(resp.StatusCode); err != nil {
		return nil, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, typed(CauseUnavailable, resp.StatusCode)
	}
	if len(raw) > maxBody {
		return nil, nil, typed(CauseInventoryTooLarge, resp.StatusCode)
	}
	return raw, resp.Header, nil
}
