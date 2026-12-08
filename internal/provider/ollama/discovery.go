package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type modelRecord = ollamatags.Model

// RelayLocalModelNote marks a model on the signed-in relay whose show facts
// prove local weights. It is an advisory picker note (frontend
// composerModelReason.ts), never a block: sending it is refused before
// anything is sent with a sentence naming the local connection.
const RelayLocalModelNote = "ollama: local_model_unavailable_on_cloud_relay"

func (a *Adapter) list(ctx context.Context, c seam.CredentialHandle, discovery bool) ([]modelRecord, string, error) {
	var raw json.RawMessage
	requestID, err := a.metadataRead(ctx, http.MethodGet, "/api/tags", nil, c, &raw, discovery && (a.local || a.relay))
	if err != nil {
		return nil, "", err
	}
	models, err := ollamatags.Decode(raw)
	if errors.Is(err, ollamatags.ErrMissing) {
		return nil, "", fail("model_inventory_missing")
	}
	if errors.Is(err, ollamatags.ErrLimit) {
		return nil, "", fail("model_inventory_limit_exceeded")
	}
	if err != nil {
		return nil, "", fail("invalid_model_inventory")
	}
	return models, requestID, nil
}

// Discovery observes the daemon inventory and qualifies each model for this route.
func (a *Adapter) DiscoverModels(ctx context.Context, c seam.CredentialHandle) (seam.ProviderModelList, error) {
	models, requestID, err := a.list(ctx, c, true)
	if err != nil {
		return seam.ProviderModelList{}, err
	}
	reason := ""
	if a.relay {
		if err := a.cloudEnabled(ctx, c); err != nil {
			if ctx.Err() != nil {
				return seam.ProviderModelList{}, ctx.Err()
			}
			reason = err.Error()
		}
	}
	result := seam.ProviderModelList{Models: make([]seam.ProviderModel, 0, len(models)), ProviderRequestID: requestID}
	retainedTags := make([]modelRecord, 0, len(models))
	for _, m := range models {
		id := m.ID()
		unavailable := reason
		// One Ollama is one account with a local route and a cloud relay route
		// (project lead, 2026-11-10). Each route lists the models it serves: the local
		// route the ones held on this computer, the relay the ones the daemon
		// forwards. Listing all of them on both, with the other route's marked
		// unavailable, showed every model twice in the one account.
		remote := m.RemoteHost != "" || m.RemoteModel != ""
		if (a.local && remote) || (a.relay && !remote) {
			continue
		}
		if a.relay && m.RemoteHost != "" && !exactCloudOrigin(m.RemoteHost) {
			unavailable = "ollama: model_destination_mismatch"
		}
		var contextLength *int64
		if m.Details.ContextLength != nil {
			value := *m.Details.ContextLength
			contextLength = &value
		}
		// /api/tags capabilities are the fallback image fact: show enrichment
		// replaces them when it answers and keeps them when it fails, so a model
		// whose show call failed is still known as text-only or vision.
		var capabilities *seam.ModelCapabilities
		if modalities := ollamatags.InputModalities(m.Capabilities); modalities != nil {
			capabilities = &seam.ModelCapabilities{InputModalities: modalities}
		}
		retainedTags = append(retainedTags, m)
		result.Models = append(result.Models, seam.ProviderModel{ID: id, DisplayName: m.Name, Digest: m.Digest,
			RemoteHost: m.RemoteHost, RemoteModel: m.RemoteModel, Methods: append([]string(nil), m.Capabilities...),
			InputTokenLimit: contextLength, UnavailableReason: unavailable, Capabilities: capabilities})
	}
	observed := newShowObservations(len(result.Models))
	observed.seedModelFacts(retainedTags)
	if err := onboardingkey.EnrichOllamaModelFactsObserved(ctx, result.Models, func(showCtx context.Context, modelID string) ([]byte, error) {
		body, _ := json.Marshal(map[string]string{"model": modelID})
		var raw json.RawMessage
		if _, err := a.metadata(showCtx, http.MethodPost, "/api/show", body, c, &raw); err != nil {
			return nil, err
		}
		return raw, nil
	}, observed.observe); err != nil {
		if ctx.Err() != nil {
			return seam.ProviderModelList{}, ctx.Err()
		}
		a.log.Warn("ollama model show enrichment unavailable", "route_type", a.routeType(), "endpoint_host", a.host(), "cause", boundedError(err))
	}
	a.applyRouteFacts(result.Models, observed)
	return result, nil
}

func hasCapability(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func exactCloudOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "ollama.com") && (u.Port() == "" || u.Port() == "443") && u.User == nil && u.Opaque == "" && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func (a *Adapter) routeType() string {
	switch {
	case a.local:
		return localRoute
	case a.relay:
		return relayRoute
	}
	return cloudRoute
}
