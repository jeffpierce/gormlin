package onboardingkey

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/provider/gemini"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxDiscoveryBody = 8 << 20

// AnthropicVersionHeader and AnthropicOAuthBetaHeader are the header values the
// anthropic.subscription.messages route already sends. The
// anthropic-subscription-token provider of the 2026-09-21 widening
// (contracts/catalog/onboarding-api-key.v1.md) reads inventory with exactly this set,
// so the values live once, here, beside the request that uses them.
const (
	AnthropicVersionHeader   = "2023-06-01"
	AnthropicOAuthBetaHeader = "oauth-2025-04-20"
)

// providerOrigins is the fixed official origin per provider. An inventory request
// may reach no other origin: proxies and redirects are disabled and the path is
// chosen here, never taken from a reply.
var providerOrigins = map[seam.APIKeyProvider]string{
	seam.APIKeyProviderOpenAI:    "https://api.openai.com",
	seam.APIKeyProviderAnthropic: "https://api.anthropic.com",
	seam.APIKeyProviderGemini:    "https://generativelanguage.googleapis.com",
	// 2026-09-21 widening. Ollama's cloud relay lists with /api/tags; the
	// subscription token lists the same Messages catalog the subscription
	// route lists, on Anthropic's own origin.
	seam.APIKeyProviderOllama:                     "https://ollama.com",
	seam.APIKeyProviderAnthropicSubscriptionToken: "https://api.anthropic.com",
}

// providerListPath is the one bounded model-list path per provider.
var providerListPath = map[seam.APIKeyProvider]string{
	seam.APIKeyProviderOpenAI:                     "/v1/models",
	seam.APIKeyProviderAnthropic:                  "/v1/models",
	seam.APIKeyProviderOllama:                     "/api/tags",
	seam.APIKeyProviderAnthropicSubscriptionToken: "/v1/models",
}

// ListProviderModels is the exported keyed-provider listing entry point,
// reused by providerhost's source-models command (seam.KeyedModelLister
// shape) so each provider's inventory decode has exactly one owner. It builds
// its own bounded, hardened client — no proxy, redirects stopped at the first
// response — rather than accepting one from the caller. Same origins, paths,
// headers, and decoders as Connect inventory observation: discoverModels is the only
// implementation.
func ListProviderModels(ctx context.Context, provider seam.APIKeyProvider, key string) ([]seam.ProviderModel, error) {
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return discoverModels(ctx, client, provider, key)
}

// ListProviderModelsWithCredential runs the same bounded inventory request used
// by onboarding, with the exact credential handle and HTTP route selected by an
// enrolled account. The handle stays inside the request frame.
func ListProviderModelsWithCredential(ctx context.Context, client *http.Client, provider seam.APIKeyProvider,
	baseURL string, credential seam.HTTPCredentialHandle) (seam.ProviderModelList, error) {
	if client == nil || credential == nil || credential.ReferenceID() == "" || credential.Generation() <= 0 {
		return seam.ProviderModelList{}, invalid("credential_absent")
	}
	return discoverModelsWithAuthReceipt(ctx, client, provider, baseURL, credential.Apply)
}

// DecodeAnthropicModels is the exported Anthropic inventory decoder, reused by
// the claude-signin-file source-models listing (providerhost) so the /v1/models
// body shape has exactly one owner. No behavior change: decodeAnthropic stays
// the only implementation.
func DecodeAnthropicModels(raw []byte) ([]seam.ProviderModel, error) { return decodeAnthropic(raw) }

func discoverModels(ctx context.Context, client *http.Client, provider seam.APIKeyProvider, key string) ([]seam.ProviderModel, error) {
	origin, ok := providerOrigins[provider]
	if !ok {
		return nil, invalid("provider_unsupported")
	}
	return discoverModelsWithAuth(ctx, client, provider, origin, func(req *http.Request) error {
		applyVerifyHeaders(req, provider, key)
		return nil
	})
}

func discoverModelsWithAuth(ctx context.Context, client *http.Client, provider seam.APIKeyProvider,
	origin string, apply func(*http.Request) error) ([]seam.ProviderModel, error) {
	listing, err := discoverModelsWithAuthReceipt(ctx, client, provider, origin, apply)
	return listing.Models, err
}

func discoverModelsWithAuthReceipt(ctx context.Context, client *http.Client, provider seam.APIKeyProvider,
	origin string, apply func(*http.Request) error) (seam.ProviderModelList, error) {
	// An empty origin is this route's missing base URL, not an unsupported
	// provider: the two must never read the same to the user.
	if origin == "" {
		return seam.ProviderModelList{}, invalid("listing_origin_missing")
	}
	if apply == nil {
		return seam.ProviderModelList{}, invalid("credential_absent")
	}
	if provider == seam.APIKeyProviderGemini {
		observedClient, auth := geminiAuthClient(client)
		listing, err := gemini.DiscoverModelsWithHTTP(ctx, observedClient, origin, apply)
		if err != nil {
			if auth.invalidKey {
				return seam.ProviderModelList{}, invalid("api_key_invalid")
			}
			return seam.ProviderModelList{}, mapGeminiDiscoveryError(err)
		}
		return listing, nil
	}
	path, ok := providerListPath[provider]
	if !ok {
		return seam.ProviderModelList{}, invalid("provider_unsupported")
	}
	if provider == seam.APIKeyProviderAnthropic || provider == seam.APIKeyProviderAnthropicSubscriptionToken {
		return discoverAnthropicPages(ctx, client, provider, origin, apply)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil)
	if err != nil {
		return seam.ProviderModelList{}, invalid("request_build_failed")
	}
	if provider == seam.APIKeyProviderAnthropic || provider == seam.APIKeyProviderAnthropicSubscriptionToken {
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", AnthropicVersionHeader)
	}
	if err := apply(req); err != nil {
		return seam.ProviderModelList{}, invalid("credential_absent")
	}
	resp, err := readhttp.Do(client, req, modelReadRoute(provider))
	if err != nil {
		if ctx.Err() != nil {
			return seam.ProviderModelList{}, ctx.Err()
		}
		return seam.ProviderModelList{}, invalid("provider_unavailable")
	}
	defer resp.Body.Close()
	// Only an authentication refusal is reported as a rejected credential. Any
	// other non-2xx status is a provider the host could not read an inventory
	// from: claiming the credential was rejected there would assert a state the
	// host never observed.
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return seam.ProviderModelList{}, invalid("credential_rejected")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return seam.ProviderModelList{}, unavailableStatus(resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryBody+1))
	if err != nil || len(raw) > maxDiscoveryBody {
		return seam.ProviderModelList{}, invalid("inventory_too_large")
	}
	var models []seam.ProviderModel
	switch provider {
	case seam.APIKeyProviderOpenAI:
		models, err = decodeOpenAI(raw)
	case seam.APIKeyProviderAnthropic, seam.APIKeyProviderAnthropicSubscriptionToken:
		// The subscription token lists the same Messages catalog, so it reuses
		// the one decoder that owns that body shape.
		models, err = decodeAnthropic(raw)
	case seam.APIKeyProviderOllama:
		models, err = DecodeOllamaTags(raw, true)
	default:
		return seam.ProviderModelList{}, invalid("provider_unsupported")
	}
	if err != nil {
		return seam.ProviderModelList{}, err
	}
	if provider == seam.APIKeyProviderOllama {
		err = EnrichOllamaModelFacts(ctx, models, func(showCtx context.Context, modelID string) ([]byte, error) {
			return fetchOllamaShow(showCtx, client, origin, apply, modelID)
		})
		if err != nil {
			if ctx.Err() != nil {
				return seam.ProviderModelList{}, ctx.Err()
			}
			return seam.ProviderModelList{}, invalid("provider_unavailable")
		}
	}
	requestID := resp.Header.Get("request-id")
	if provider == seam.APIKeyProviderOpenAI {
		requestID = resp.Header.Get("x-request-id")
	}
	return seam.ProviderModelList{Models: models, ProviderRequestID: requestID}, nil
}

func fetchOllamaShow(ctx context.Context, client *http.Client, origin string,
	apply func(*http.Request) error, modelID string) ([]byte, error) {
	body, _ := json.Marshal(map[string]string{"model": modelID})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/show", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if err := apply(request); err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, errors.New("ollama show unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxDiscoveryBody+1))
	if err != nil || len(raw) > maxDiscoveryBody {
		return nil, errors.New("ollama show metadata invalid")
	}
	return raw, nil
}

func mapGeminiDiscoveryError(err error) error {
	if err == nil {
		return nil
	}
	var httpErr *gemini.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.Code == http.StatusUnauthorized || httpErr.Code == http.StatusForbidden {
			return invalid("credential_rejected")
		}
		return unavailableStatus(httpErr.Code)
	}
	reason, ok := gemini.DiscoveryReason(err)
	if !ok {
		return err
	}
	switch reason {
	case "credential_apply_failed":
		return invalid("credential_absent")
	case "discovery_transport_failed":
		return invalid("provider_unavailable")
	case "discovery_response_invalid":
		return invalid("inventory_invalid")
	case "model_inventory_limit_exceeded":
		return invalid("inventory_limit_exceeded")
	case "discovery_page_token_repeated", "invalid_discovery_page_token", "invalid_model_inventory":
		return invalid("inventory_invalid")
	default:
		return invalid(reason)
	}
}

// applyVerifyHeaders puts the credential on the request and nowhere else. Each
// provider's header set is the one its own route already uses; the value is
// never logged, digested, or copied into a reply.
func applyVerifyHeaders(req *http.Request, provider seam.APIKeyProvider, key string) {
	switch provider {
	case seam.APIKeyProviderGemini:
		req.Header.Set("x-goog-api-key", key)
	case seam.APIKeyProviderAnthropic:
		req.Header.Set("x-api-key", key)
		req.Header.Set("anthropic-version", AnthropicVersionHeader)
	case seam.APIKeyProviderAnthropicSubscriptionToken:
		// Exactly the subscription route's header set: a setup-token value is a
		// subscription credential, not an API key, and x-api-key would not
		// carry it.
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", AnthropicVersionHeader)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("anthropic-beta", AnthropicOAuthBetaHeader)
	case seam.APIKeyProviderOllama:
		// The cloud lister's own bearer scheme.
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
	default:
		req.Header.Set("Authorization", "Bearer "+key)
	}
}
