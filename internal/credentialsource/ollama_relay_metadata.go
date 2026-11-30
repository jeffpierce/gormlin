package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitKindRelayMetadata is the unit_kind of one read of a local Ollama
// daemon's relay metadata (GET /api/status, POST /api/me). Its event is
// written once the answer is judged: status, body read and decode. A GET's
// wire attempts (readhttp) are its children.
const UnitKindRelayMetadata = "credential.ollama_relay.metadata"

func relayMetadata(ctx context.Context, client *http.Client, endpoint, method, path string, body []byte, target any) (err error) {
	ctx, unit := diag.StartUnit(ctx, nil, diag.UnitSpec{Kind: UnitKindRelayMetadata, Module: seam.ModuleCredential})
	defer unit.End(&err)
	unit.Set("method", method)
	unit.Set("path", path)
	if client == nil || endpoint == "" || (method != http.MethodGet && method != http.MethodPost) {
		unit.SetEffect(seam.EffectNone)
		return relayFailed(unit, errRelayMetadata, "invalid_metadata_request", seam.PhaseValidation, nil)
	}
	requestCtx, cancel := context.WithTimeout(ctx, ollamaRelayTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, method, endpoint+path, bytes.NewReader(body))
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		return relayFailed(unit, errRelayMetadata, "request_build_failed", seam.PhaseValidation, nil)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	var resp *http.Response
	if method == http.MethodGet {
		resp, err = readhttp.Do(client, req, "ollama.relay.status")
	} else {
		resp, err = client.Do(req) // POST is not a read-only GET; one try.
	}
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		// Go's connection error, not the daemon's text.
		relayFailed(unit, errRelayMetadata, "transport_failed", seam.PhaseTransport, err)
		if method == http.MethodGet {
			deferToReadAttempt(unit)
		}
		return errRelayMetadata
	}
	defer resp.Body.Close()
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		rejected := relayStatusRejected(unit, method, path, resp.StatusCode)
		if method == http.MethodGet && resp.StatusCode >= 400 {
			// readhttp records every 4xx and 5xx as refused or failed.
			deferToReadAttempt(unit)
		}
		return rejected
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ollamaRelayMetadataLimit+1))
	unit.Set("body_bytes", len(raw))
	switch {
	case err != nil:
		failed := relayFailed(unit, errRelayMetadata, "body_read_failed", seam.PhaseTransport, err)
		if method == http.MethodGet {
			// The GET's body is readhttp's held answer: its attempt event
			// already records the broken or stopped read.
			deferToReadAttempt(unit)
		}
		return failed
	case len(raw) > ollamaRelayMetadataLimit:
		return relayFailed(unit, errRelayMetadata, "body_too_large", seam.PhaseProvider, nil)
	case json.Unmarshal(raw, target) != nil:
		return relayFailed(unit, errRelayMetadata, "invalid_json", seam.PhaseProvider, nil)
	}
	return nil
}

// relayFailed ends the read failed with a named cause; goErr (a Go connection
// or read error, never the daemon's body) stays in the chain.
func relayFailed(unit *diag.Unit, returned *relayObservationError, cause string, phase seam.Phase, goErr error) error {
	c := seam.Cause{Source: "credential.ollama_relay", Type: cause, Phase: phase,
		Detail: "Reading Ollama's relay metadata failed (" + cause + ")."}
	if goErr != nil {
		c.Chain = []string{goErr.Error()}
	}
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetCause(c)
	return returned
}

// deferToReadAttempt names the GET's attempt event (readhttp) as the record of
// a failure both saw: that event writes the one ERROR, and this read keeps its
// cause without paging again. Size and decode failures stay this read's own.
func deferToReadAttempt(unit *diag.Unit) {
	unit.SetOutcome(seam.UnitOutcomeCompleted)
	unit.Set("outcome_of_record", "read_attempt")
}

// relayStatusError is a relay read answered with a status other than 200. It
// is errRelayStatus to every caller (errors.As finds the observation reason)
// and keeps the status, which the bare sentinel dropped.
type relayStatusError struct{ status int }

func (e *relayStatusError) Error() string {
	return errRelayStatus.reason + " (HTTP " + strconv.Itoa(e.status) + ")"
}
func (e *relayStatusError) Unwrap() error { return errRelayStatus }

// relayStatusRejected ends a read the daemon answered with a status other
// than 200: a 4xx is the daemon refusing the read, any other status a failed
// read. The status is kept on the event and on the returned error.
func relayStatusRejected(unit *diag.Unit, method, path string, status int) error {
	c := seam.Cause{Source: "credential.ollama_relay", Type: errRelayStatus.reason, Phase: seam.PhaseProvider,
		Detail: "Ollama answered HTTP " + strconv.Itoa(status) + " to " + method + " " + path + ".",
		Chain:  []string{"http_status=" + strconv.Itoa(status)}}
	if status >= 400 && status < 500 {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		c.Retryability = seam.RetryExplicitPolicyOnly
	} else {
		unit.SetOutcome(seam.UnitOutcomeFailed)
		c.Retryability = seam.RetrySafeAfterBackoff
	}
	unit.SetCause(c)
	return &relayStatusError{status: status}
}
