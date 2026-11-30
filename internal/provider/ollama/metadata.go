package ollama

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// metadata reads one metadata endpoint into target. Its unit ends once the
// answer is judged: the status, the body read and the JSON decode, so a 401,
// an unreadable body or Ollama's own error envelope is the read's outcome, not
// a completed attempt.
func (a *Adapter) metadata(ctx context.Context, method, endpoint string, body []byte, c seam.CredentialHandle, target any) (requestID string, err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindMetadata})
	defer unit.End(&err)
	unit.Set("endpoint", endpoint)
	unit.Set("method", method)
	r, err := a.request(ctx, method, endpoint, body, c)
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		setCause(unit, err, seam.PhaseCredential)
		return "", err
	}
	var resp *http.Response
	if method == http.MethodGet {
		resp, err = readhttp.Do(a.client, r, metadataRoute(endpoint))
	} else {
		resp, err = a.client.Do(r) // POST metadata is not a read-only GET; one try.
	}
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		kind := dialFailureKind(err)
		unit.Set("dial_failure_kind", kind)
		failure := transportFail("metadata_transport_failed", kind)
		unit.SetCause(seam.Cause{Source: "provider.ollama", Type: "metadata_transport_failed", Phase: seam.PhaseTransport,
			Detail: "Reading " + endpoint + " from Ollama failed on the connection.", Chain: []string{err.Error()}})
		unit.SetOutcome(seam.UnitOutcomeFailed)
		if method == http.MethodGet {
			deferToReadAttempt(unit)
		}
		return "", failure
	}
	defer resp.Body.Close()
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", resp.StatusCode)
	requestID = boundedHeader(resp.Header.Get("x-request-id"))
	unit.Set("request_id", requestID)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// A 4xx is Ollama declining the read (the caller maps it); a 5xx failed.
		unit.SetOutcome(seam.UnitOutcomeFailed)
		if resp.StatusCode < 500 {
			unit.SetOutcome(seam.UnitOutcomeRefused)
		}
		unit.SetCause(seam.Cause{Source: "provider.ollama", Type: "http_rejected", Phase: seam.PhaseProvider,
			Detail: "HTTP " + strconv.Itoa(resp.StatusCode) + " from " + endpoint})
		if method == http.MethodGet && resp.StatusCode >= 400 {
			// readhttp records every 4xx and 5xx as refused or failed.
			deferToReadAttempt(unit)
		}
		return "", &HTTPError{Code: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, metadataLimit+1))
	unit.Set("body_bytes", len(raw))
	if err != nil {
		failure := metadataFailed(unit, "metadata_read_failed", seam.PhaseTransport, err)
		if method == http.MethodGet {
			// The GET's body is readhttp's held answer: its attempt event already
			// records the broken or stopped read (attempt_body.go).
			deferToReadAttempt(unit)
		}
		return "", failure
	}
	if len(raw) > metadataLimit {
		return "", metadataFailed(unit, "metadata_size_exceeded", seam.PhaseProvider, nil)
	}
	var envelope struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &envelope) != nil || json.Unmarshal(raw, target) != nil {
		return "", metadataFailed(unit, "metadata_invalid_json", seam.PhaseProvider, nil)
	}
	if envelope.Error != "" {
		// Ollama's reason can echo request text: its length only.
		unit.Set("provider_message_bytes", len(envelope.Error))
		return "", metadataFailed(unit, "metadata_provider_error", seam.PhaseProvider, nil)
	}
	return requestID, nil
}

// metadataFailed ends a read whose answer could not be accepted. readErr is
// the body read's own error (Go's text, never Ollama's), kept in the chain.
func metadataFailed(unit *diag.Unit, reason string, phase seam.Phase, readErr error) error {
	c := seam.Cause{Source: "provider.ollama", Type: reason, Phase: phase,
		Detail: "Ollama answered, but Gormlin could not accept the metadata (" + reason + ")."}
	if readErr != nil {
		c.Chain = []string{readErr.Error()}
	}
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetCause(c)
	return fail(reason)
}

// deferToReadAttempt names the GET's attempt event (readhttp) as the record of
// a failure both saw: that event writes the one ERROR, and this read keeps the
// cause it set without paging for it a second time. Decode, size and Ollama
// error-envelope failures are this read's own and never defer.
func deferToReadAttempt(unit *diag.Unit) {
	unit.SetOutcome(seam.UnitOutcomeCompleted)
	unit.Set("outcome_of_record", "read_attempt")
}

func metadataRoute(endpoint string) string {
	switch endpoint {
	case "/api/tags":
		return "ollama.models"
	case "/api/status":
		return "ollama.status"
	}
	return "ollama.metadata"
}
