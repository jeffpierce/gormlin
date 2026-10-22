package anthropic

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/retryafter"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Transport mechanics only: request construction, one send, and raw
// status/header/body capture on a non-2xx response.
// Classification of what a status code MEANS (retryable? fallback? presented
// how?) is explicitly out of scope here; it belongs to
// seam.OutcomeClassifier (ports.go:158-166). This file only ever produces
// evidence.

const (
	// apiBaseURL is the fixed base for the selected subscription messages
	// route (provider-account-route-contract.v1.md "First: Anthropic
	// subscription messages" row). It is not read from configuration: the
	// selected route is direct HTTP to Anthropic, never a configured legacy
	// CLI base URL.
	apiBaseURL = "https://api.anthropic.com"
	// messagesPath is the one endpoint this route ever calls.
	messagesPath = "/v1/messages"
	// apiVersion is the frozen anthropic-version header value for this route.
	apiVersion = "2023-06-01"
)

// errorBodyPrefixLimit bounds the body prefix BodyPrefix() exposes to a
// classifier outside this package. It exists for a classifier that reads
// providerError through errors.As, not for anything durable: seam.Evidence
// has no body field (receipt.go), and UnderlyingCause explicitly forbids raw
// response bodies in every field (errors.go doc comment). Nothing in this
// package logs or copies the prefix into any seam-typed value.
const errorBodyPrefixLimit = 512

// errorBodyClassifyLimit bounds how much of a non-2xx body this package reads
// for its own local classification. Anthropic's preserved-thinking 400 is
// already about 420 bytes in its error envelope and may end with a sentence
// naming the first changed message, so a 512-byte read can truncate the JSON
// and hide the documented recovery. The extra bytes are read into memory only,
// never logged, persisted or returned outside this package.
const errorBodyClassifyLimit = 8 << 10

// transport owns the low-level HTTP mechanics for one adapter. It holds no
// mutable state after construction, so a *transport is safe to share across
// concurrent Dispatch calls without a lock.
type transport struct {
	httpClient *http.Client
	baseURL    string
}

func newTransport(httpClient *http.Client, baseURL string) *transport {
	return &transport{httpClient: httpClient, baseURL: baseURL}
}

// newRequest builds one *http.Request bound to ctx. Auth is applied last so
// a credential failure surfaces distinctly
// from a request-construction failure.
// beta, when set, is a Gormlin-requested anthropic-beta value. It is merged
// after the credential applies its own (the subscription route's OAuth beta)
// so neither value is lost.
func (t *transport) newRequest(ctx context.Context, body []byte, cred seam.HTTPCredentialHandle, beta string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+messagesPath, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("anthropic: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-version", apiVersion)
	if err := cred.Apply(req); err != nil {
		return nil, fmt.Errorf("anthropic: apply credential: %w", err)
	}
	if beta != "" {
		if existing := req.Header.Get("anthropic-beta"); existing != "" {
			beta = existing + "," + beta
		}
		req.Header.Set("anthropic-beta", beta)
	}
	return req, nil
}

// sendTrace records whether request bytes could have left this process. With
// no headers written, a DNS, dial or TLS failure proves nothing was sent.
type sendTrace struct {
	gotConn      atomic.Bool
	wroteHeaders atomic.Bool
}

// send performs one request. A transport error cannot prove that Anthropic did
// not receive a paid POST, even when the caller has no effect observer; the
// trace lets transportNoSend prove the narrower case where nothing was sent.
// A non-nil *http.Response, whatever its status code, is returned as-is:
// status classification is the caller's caller's job, never this function's.
func (t *transport) send(ctx context.Context, body []byte, cred seam.HTTPCredentialHandle, beforeEffect func(context.Context) error, beta string, trace *sendTrace) (*http.Response, error) {
	if trace != nil {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn:      func(httptrace.GotConnInfo) { trace.gotConn.Store(true) },
			WroteHeaders: func() { trace.wroteHeaders.Store(true) },
		})
	}
	req, err := t.newRequest(ctx, body, cred, beta)
	if err != nil {
		return nil, err
	}
	if beforeEffect != nil {
		if err := beforeEffect(ctx); err != nil {
			return nil, fmt.Errorf("anthropic: usage preflight: %w", err)
		}
	}
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anthropic: send request: %w", err)
	}
	return resp, nil
}

// captureNon2xx reads and closes resp.Body, returning the bounded
// seam.Evidence row for the receipt plus a providerError carrying the raw
// facts (status, request id, retry-after, a body prefix) for a classifier
// that wants more than the receipt-shaped row can hold. The evidence row
// never carries the body; only providerError.bodyPrefix does, and nothing in
// this package logs or serializes that field.
func captureNon2xx(resp *http.Response) (seam.Evidence, error) {
	defer resp.Body.Close()

	requestID := resp.Header.Get("request-id")
	if requestID == "" {
		requestID = resp.Header.Get("x-request-id")
	}

	retryAfterMS := retryafter.FromHeaders(resp.Header, time.Now())

	prefix := make([]byte, errorBodyClassifyLimit)
	n, _ := io.ReadFull(resp.Body, prefix) // short/empty body is normal, not an error
	prefix = prefix[:n]

	ev := seam.Evidence{
		Source:            "anthropic.messages",
		ProviderRequestID: requestID,
		ProviderStatus:    strconv.Itoa(resp.StatusCode),
		RetryAfterMS:      retryAfterMS,
		RedactionStatus:   "body_excluded",
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		ev.ProviderErrorCode = anthropic429Category(prefix, retryAfterMS)
	}
	return ev, &providerError{
		status:       resp.StatusCode,
		requestID:    requestID,
		retryAfterMS: retryAfterMS,
		bodyPrefix:   prefix,
	}
}

// providerError is the raw non-2xx evidence this package can produce.
// Deliberately NOT seam.TypedError: minting a code, retryability, or
// presentation is seam.OutcomeClassifier's job (ports.go:158-166), not this
// adapter's. A caller that wants more than Error()'s bounded summary recovers
// this concrete type with errors.As.
type providerError struct {
	status       int
	requestID    string
	retryAfterMS *int64
	// bodyPrefix is the first ≤8 KiB of the raw response body, read for this
	// package's own classification. Only its first 512 bytes are exposed,
	// through BodyPrefix(); Error() never includes it, so a %w-wrapped log
	// line can never leak it by accident.
	bodyPrefix []byte
}

// Error renders a bounded, secret-free, body-free summary. This is the string
// that ends up in seam.UnderlyingCause.Message when a caller wraps this error
// (see internal/message/dispatch.go's dispatchErr.Error() usage), so it must
// stay exactly this bounded.
func (e *providerError) Error() string {
	if e.requestID != "" {
		return fmt.Sprintf("anthropic: provider responded %d (request-id %s)", e.status, e.requestID)
	}
	return fmt.Sprintf("anthropic: provider responded %d", e.status)
}

// Status is the raw HTTP status code.
func (e *providerError) Status() int { return e.status }

// RequestID is the provider's own request identifier, or "" if none was sent.
func (e *providerError) RequestID() string { return e.requestID }

// RetryAfterMS is the parsed Retry-After header in milliseconds, or nil if
// the header was absent or unparseable.
func (e *providerError) RetryAfterMS() *int64 { return e.retryAfterMS }

// BodyPrefix returns the first ≤512 bytes of the raw error body. Callers must
// not log, persist, or otherwise widen its exposure: it exists solely so a
// classifier can inspect provider-specific error shapes it does not yet have
// a typed code for.
func (e *providerError) BodyPrefix() []byte {
	if len(e.bodyPrefix) > errorBodyPrefixLimit {
		return e.bodyPrefix[:errorBodyPrefixLimit]
	}
	return e.bodyPrefix
}
