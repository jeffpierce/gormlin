package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const metadataLimit = 8 << 20
const requestLimit = 32 << 20
const providerErrorLimit = 64 << 10

type HTTPError struct {
	Code              int
	ProviderErrorCode string
	// ProviderMessage is Ollama's sanitized one-line error reason (<=240 runes).
	ProviderMessage string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("ollama: HTTP status %d", e.Code) }
func (e *HTTPError) Status() int   { return e.Code }

func (e *HTTPError) DispatchCause() seam.UnderlyingCause {
	typ, message := "http_rejected", e.Error()
	if e.ProviderErrorCode == "model_not_found" {
		typ, message = e.ProviderErrorCode, "Ollama reports the selected model was not found."
	} else if e.ProviderErrorCode != "" {
		typ = e.ProviderErrorCode
		message = fmt.Sprintf("Ollama rejected the request (HTTP %d): %s", e.Code, e.ProviderMessage)
	}
	return seam.UnderlyingCause{Source: "provider.ollama", Type: typ, Message: message, ProviderStatus: strconv.Itoa(e.Code)}
}

// durableDetail is the event's wording of the rejection: Ollama's own text is
// replaced by its classified code.
func (e *HTTPError) durableDetail() string {
	if e.ProviderErrorCode != "" && e.ProviderErrorCode != "model_not_found" {
		return fmt.Sprintf("Ollama rejected the request (HTTP %d, %s).", e.Code, e.ProviderErrorCode)
	}
	return e.DispatchCause().Message
}

func chatHTTPError(status int, body io.Reader, selectedModel string) *HTTPError {
	e := &HTTPError{Code: status}
	raw, err := io.ReadAll(io.LimitReader(body, providerErrorLimit+1))
	if err != nil || len(raw) > providerErrorLimit {
		return e
	}
	var wire struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return e
	}
	if status == http.StatusNotFound && len(selectedModel) > 0 && len(selectedModel) <= 512 && !strings.ContainsAny(selectedModel, "\r\n") &&
		wire.Error == fmt.Sprintf("model '%s' not found", selectedModel) {
		e.ProviderErrorCode = "model_not_found"
		return e
	}
	if e.ProviderMessage = sanitizeProviderMessage(wire.Error); e.ProviderMessage != "" {
		e.ProviderErrorCode = classifyHTTPRejection(status, e.ProviderMessage)
	}
	return e
}

func boundedHeader(value string) string {
	if len(value) > 256 || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	return value
}

func (a *Adapter) request(ctx context.Context, method, endpoint string, body []byte, c seam.CredentialHandle) (*http.Request, error) {
	if err := a.qualifyCredential(c); err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, method, a.base+endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fail("request_construction_failed")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, application/x-ndjson")
	if err := c.(seam.HTTPCredentialHandle).Apply(r); err != nil {
		return nil, credentialApplyFailure(err)
	}
	if r.URL.String() != a.base+endpoint || r.Method != method {
		return nil, fail("credential_changed_request_target")
	}
	if a.local && r.Header.Get("Authorization") != "" {
		return nil, fail("local_policy_applied_authentication")
	}
	return r, nil
}

func (a *Adapter) metadata(ctx context.Context, method, endpoint string, body []byte, c seam.CredentialHandle, target any) (string, error) {
	r, err := a.request(ctx, method, endpoint, body, c)
	if err != nil {
		return "", err
	}
	var resp *http.Response
	if method == http.MethodGet {
		route := "ollama.metadata"
		if endpoint == "/api/tags" {
			route = "ollama.models"
		} else if endpoint == "/api/status" {
			route = "ollama.status"
		}
		resp, err = readhttp.Do(a.client, r, route)
	} else {
		resp, err = a.post(ctx, r, endpoint) // POST metadata is not a read-only GET.
	}
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", transportFail("metadata_transport_failed", dialFailureKind(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &HTTPError{Code: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, metadataLimit+1))
	if err != nil {
		return "", fail("metadata_read_failed")
	}
	if len(raw) > metadataLimit {
		return "", fail("metadata_size_exceeded")
	}
	var envelope struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil || json.Unmarshal(raw, target) != nil {
		return "", fail("metadata_invalid_json")
	}
	if envelope.Error != "" {
		return "", fail("metadata_provider_error")
	}
	return boundedHeader(resp.Header.Get("x-request-id")), nil
}

// post sends one POST metadata read as its own attempt with its own event.
// The event is written once the reply's headers are in; the caller reads and
// judges the body.
func (a *Adapter) post(ctx context.Context, r *http.Request, endpoint string) (resp *http.Response, err error) {
	_, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindMetadata})
	defer unit.End(&err)
	unit.Set("endpoint", endpoint)
	resp, err = a.client.Do(r)
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		if kind := dialFailureKind(err); kind != "" {
			unit.Set("dial_failure_kind", kind)
		}
		return nil, err
	}
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", resp.StatusCode)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		unit.SetOutcome(seam.UnitOutcomeFailed)
		unit.SetCause(seam.Cause{Source: "provider.ollama", Type: "http_rejected", Phase: seam.PhaseProvider,
			Detail: "HTTP " + strconv.Itoa(resp.StatusCode) + " from " + endpoint})
	}
	return resp, nil
}
