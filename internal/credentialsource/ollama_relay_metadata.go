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
			// The GET's own attempt event (readhttp) is the failure of record and
			// writes its one ERROR; this read only names what it saw.
			unit.SetOutcome(seam.UnitOutcomeCompleted)
			unit.Set("outcome_of_record", "read_attempt")
		}
		return errRelayMetadata
	}
	defer resp.Body.Close()
	unit.SetEffect(seam.EffectObserved)
	unit.Set("status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		unit.SetOutcome(seam.UnitOutcomeRefused)
		unit.SetCause(seam.Cause{Source: "credential.ollama_relay", Type: errRelayStatus.reason, Phase: seam.PhaseProvider,
			Detail: "Ollama answered HTTP " + strconv.Itoa(resp.StatusCode) + " to " + method + " " + path + "."})
		return errRelayStatus
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ollamaRelayMetadataLimit+1))
	unit.Set("body_bytes", len(raw))
	switch {
	case err != nil:
		return relayFailed(unit, errRelayMetadata, "body_read_failed", seam.PhaseTransport, err)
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
