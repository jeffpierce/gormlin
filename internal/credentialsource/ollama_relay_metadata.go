package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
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
		return relayFailed(unit, "invalid_metadata_request", seam.PhaseValidation, nil)
	}
	requestCtx, cancel := context.WithTimeout(ctx, ollamaRelayTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, method, endpoint+path, bytes.NewReader(body))
	if err != nil {
		unit.SetEffect(seam.EffectNone)
		return relayFailed(unit, "request_build_failed", seam.PhaseValidation, nil)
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
		if err = ollamalocal.Check(endpoint, err); ollamalocal.Is(err) {
			return relayFailed(unit, ollamalocal.Cause, seam.PhaseTransport, err)
		}
		if requestCtx.Err() != nil {
			// Out of time, or the caller left: the HTTP attempt's own error,
			// which wraps the context's (errors.Is finds it) and keeps the
			// request URL and transport detail, and a GET names readhttp's
			// attempt event, as below: never the bare context error, which
			// says only that time ran out.
			if method == http.MethodGet {
				unit.SetCauseFrom(readhttp.ErrorRef(err))
			}
			return err
		}
		// Go's connection error, not the daemon's text.
		failed := relayFailed(unit, "transport_failed", seam.PhaseTransport, err)
		if method == http.MethodGet {
			// readhttp's last attempt recorded this connection failure: this read
			// stays failed and names that event, so the failure pages once.
			unit.SetCauseFrom(readhttp.ErrorRef(err))
		}
		return failed
	}
	// shared is a failure the GET's own attempt event (readhttp) also recorded
	// (a 5xx, a broken or stopped body read): once the body is closed this read
	// names that event and keeps its own outcome. A refusal is no failure
	// event, so nothing is named.
	shared := false
	defer func() {
		resp.Body.Close()
		if shared {
			unit.SetCauseFrom(readhttp.FailureRef(resp))
		}
	}()
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		shared = method == http.MethodGet && resp.StatusCode >= 400
		return relayStatusRejected(ctx, unit, method, path, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ollamaRelayMetadataLimit+1))
	unit.Set("body_bytes", len(raw))
	switch {
	case err != nil:
		shared = method == http.MethodGet // the body is readhttp's held answer
		return relayFailed(unit, "body_read_failed", seam.PhaseTransport, err)
	case len(raw) > ollamaRelayMetadataLimit:
		return relayFailed(unit, "body_too_large", seam.PhaseProvider, nil)
	case json.Unmarshal(raw, target) != nil:
		return relayFailed(unit, "invalid_json", seam.PhaseProvider, nil)
	}
	return nil
}

// relayFailed ends the read failed with a named cause; goErr (a Go connection
// or read error, never the daemon's body) stays in the chain, on the event
// and wrapped by the returned error. The returned error's observation reason
// is that cause (such as invalid_json after an HTTP 200), not
// metadata_unavailable, so the observer's held receipt and the error it
// returns name it, unless goErr is the request's deadline or cancellation (a
// body read the 5 s limit cut off): then relayObservationReason names that.
func relayFailed(unit *diag.Unit, cause string, phase seam.Phase, goErr error) error {
	c := seam.Cause{Source: "credential.ollama_relay", Type: cause, Phase: phase,
		Detail: "Reading Ollama's relay metadata failed (" + cause + ")."}
	if goErr != nil {
		c.Chain = []string{goErr.Error()}
	}
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetCause(c)
	return &relayObservationError{reason: cause, err: goErr}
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
// than 200: a 4xx is the daemon refusing the read (relayRefused), any other
// status a failed read. The status is kept on the event and on the returned
// error.
func relayStatusRejected(ctx context.Context, unit *diag.Unit, method, path string, status int) error {
	c := seam.Cause{Source: "credential.ollama_relay", Type: errRelayStatus.reason, Phase: seam.PhaseProvider,
		Detail: "Ollama answered HTTP " + strconv.Itoa(status) + " to " + method + " " + path + ".",
		Chain:  []string{"http_status=" + strconv.Itoa(status)}}
	if status >= 400 && status < 500 {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		c.Retryability = seam.RetryExplicitPolicyOnly
		relayRefused(ctx, c)
	} else {
		unit.SetOutcome(seam.UnitOutcomeFailed)
		c.Retryability = seam.RetrySafeAfterBackoff
	}
	unit.SetCause(c)
	return &relayStatusError{status: status}
}

// relayRefused is a relay read the daemon answered that still said no: a 4xx,
// or a 200 whose content refuses the observation (cloud disabled, no account
// id). No unit ends failed with it, so inside a try that is made again (route
// recovery, an automatic activation) its reason is kept as the try's failure
// and written at every level (diag.RetriedFailure): the WARN its owner writes
// when it gives up names it, not only source_observation_failed. Outside a try
// (the Diagnostics probe) this writes nothing; the caller reports it.
func relayRefused(ctx context.Context, c seam.Cause) {
	diag.RetriedFailure(ctx, nil, "Ollama relay refused the observation", UnitKindRelayMetadata, c,
		"module", string(seam.ModuleCredential))
}
