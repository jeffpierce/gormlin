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
