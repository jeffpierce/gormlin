package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// metadata reads one metadata endpoint into target. Its unit ends once the
// answer is judged: the status, the body read and the JSON decode, so a 401,
// an unreadable body or Ollama's own error envelope is the read's outcome, not
// a completed attempt.
func (a *Adapter) metadata(ctx context.Context, method, endpoint string, body []byte, c seam.CredentialHandle, target any) (requestID string, err error) {
	return a.metadataRead(ctx, method, endpoint, body, c, target, false)
}

func (a *Adapter) metadataRead(ctx context.Context, method, endpoint string, body []byte, c seam.CredentialHandle, target any, localInventory bool) (requestID string, err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindMetadata, FailureReportedByCaller: localInventory})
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
	if localInventory {
		resp, err = readhttp.DoObserved(a.client, r, metadataRoute(endpoint))
	} else if method == http.MethodGet {
		resp, err = readhttp.Do(a.client, r, metadataRoute(endpoint))
	} else {
		resp, err = a.client.Do(r) // POST metadata is not a read-only GET; one try.
	}
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err = ollamalocal.Check(a.base, err)
		kind := dialFailureKind(err)
		unit.Set("dial_failure_kind", kind)
		failure := &Error{Reason: "metadata_transport_failed", Transport: true, Kind: kind, notRunning: ollamalocal.Is(err)}
		unit.SetCause(seam.Cause{Source: "provider.ollama", Type: "metadata_transport_failed", Phase: seam.PhaseTransport,
			Detail: "Reading " + endpoint + " from Ollama failed on the connection.", Chain: []string{err.Error()}})
		unit.SetOutcome(seam.UnitOutcomeFailed)
		if method == http.MethodGet {
			// readhttp's last attempt recorded this connection failure: this read
			// stays failed and names that event, so the failure pages once.
			unit.SetCauseFrom(readhttp.ErrorRef(err))
		}
		if localInventory && errors.Is(err, context.DeadlineExceeded) {
			return "", errors.Join(failure, context.DeadlineExceeded)
		}
		return "", failure
	}
	// shared is a failure the GET's own attempt event (readhttp) also recorded:
	// a 5xx, or a body read that broke or was stopped. Once the body is closed
	// that event is written, and this read names it (SetCauseFrom) and keeps
	// its own outcome. A refusal (4xx, a final 429) is no failure event, so
	// nothing is named and both stay refusals.
	shared := false
	defer func() {
		resp.Body.Close()
		if shared {
			unit.SetCauseFrom(readhttp.FailureRef(resp))
		}
	}()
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
		shared = method == http.MethodGet && resp.StatusCode >= 400
		return "", &HTTPError{Code: resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, metadataLimit+1))
	unit.Set("body_bytes", len(raw))
	if err != nil {
		shared = method == http.MethodGet // the body is readhttp's held answer
		failure := metadataFailed(unit, "metadata_read_failed", seam.PhaseTransport, err)
		if localInventory && errors.Is(err, context.DeadlineExceeded) {
			return "", errors.Join(failure, context.DeadlineExceeded)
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

func metadataRoute(endpoint string) string {
	switch endpoint {
	case "/api/tags":
		return "ollama.models"
	case "/api/status":
		return "ollama.status"
	}
	return "ollama.metadata"
}
