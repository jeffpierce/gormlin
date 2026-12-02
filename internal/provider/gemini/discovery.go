package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type modelWire struct {
	Name                       string   `json:"name"`
	BaseModelID                string   `json:"baseModelId"`
	Version                    string   `json:"version"`
	DisplayName                string   `json:"displayName"`
	Description                string   `json:"description"`
	InputTokenLimit            *int64   `json:"inputTokenLimit"`
	OutputTokenLimit           *int64   `json:"outputTokenLimit"`
	SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
	InputModalities            []string `json:"inputModalities,omitempty"`
	SupportedInputModalities   []string `json:"supportedInputModalities,omitempty"`
	// Thinking is Google's "this model thinks" fact. It decides whether the
	// model advertises effort levels; absent means it does not think.
	Thinking *bool `json:"thinking,omitempty"`
}
type modelPage struct {
	Models        []modelWire `json:"models"`
	NextPageToken string      `json:"nextPageToken"`
}

const (
	maxDiscoveryPages = 256
	maxDiscoveryRows  = seam.ProviderModelLimit
)

func (a *Adapter) DiscoverModels(ctx context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
	cred, ok := credential.(seam.HTTPCredentialHandle)
	if !ok || cred == nil {
		return seam.ProviderModelList{}, fail("http_credential_required")
	}
	return DiscoverModelsWithHTTP(ctx, a.client, a.base, cred.Apply)
}

// DiscoveryError carries a stable, non-secret reason for an inventory
// request failure. Onboarding and enrolled-route discovery translate the
// same failure at their respective UI boundaries.
type DiscoveryError struct {
	Reason string
}

func (e *DiscoveryError) Error() string { return "gemini: " + e.Reason }

// DiscoverModelsWithHTTP is the single Gemini inventory request, pagination,
// and decoder path for both onboarding credentials and enrolled route
// credentials. applyCredential owns the provider-specific authentication
// header and is called separately for every page.
func DiscoverModelsWithHTTP(ctx context.Context, client *http.Client, base string,
	applyCredential func(*http.Request) error) (seam.ProviderModelList, error) {
	if client == nil || base == "" || applyCredential == nil {
		return seam.ProviderModelList{}, discoveryFail("discovery_configuration_invalid")
	}
	// Pagination shares one command budget; a per-page retry cannot multiply it.
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var out seam.ProviderModelList
	seen := map[string]bool{}
	seenTokens := map[string]bool{}
	pageToken := ""
	pages := 0
	rows := 0
	tally := newDiscoveryTally()
	for {
		pages++
		if pages > maxDiscoveryPages || len(out.Models) >= seam.ProviderModelLimit {
			return seam.ProviderModelList{}, discoveryFail("model_inventory_limit_exceeded")
		}
		if pageToken != "" {
			if seenTokens[pageToken] {
				return seam.ProviderModelList{}, discoveryFail("discovery_page_token_repeated")
			}
			seenTokens[pageToken] = true
		}
		path := "/v1beta/models?pageSize=1000"
		if pageToken != "" {
			path += "&pageToken=" + urlQuery(pageToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
		if err != nil {
			return seam.ProviderModelList{}, discoveryFail("discovery_request_build_failed")
		}
		if err := applyCredential(req); err != nil {
			return seam.ProviderModelList{}, discoveryFail("credential_apply_failed")
		}
		resp, err := readhttp.Do(client, req, "gemini.models")
		if err != nil {
			if ctx.Err() != nil {
				return seam.ProviderModelList{}, ctx.Err()
			}
			return seam.ProviderModelList{}, discoveryFail("discovery_transport_failed")
		}
		requestID := boundedHeader(resp.Header.Get("x-request-id"))
		if out.ProviderRequestID == "" {
			out.ProviderRequestID = requestID
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			// Keep Google's envelope (API_KEY_INVALID, SERVICE_DISABLED, ...)
			// so an inventory failure names its cause like a dispatch does.
			httpErr := readHTTPError(resp.StatusCode, resp.Body)
			resp.Body.Close()
			slog.Default().With("module", string(seam.ModuleProviderGemini)).WarnContext(ctx, "gemini model inventory rejected",
				"status", httpErr.Code, "google_status", httpErr.GoogleStatus, "reason", httpErr.Reason,
				"request_id", requestID, "message", httpErr.Message, "effect", "model list not refreshed")
			return seam.ProviderModelList{}, httpErr
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRecordBytes+1))
		resp.Body.Close()
		if readErr != nil || len(raw) > maxRecordBytes {
			return seam.ProviderModelList{}, discoveryFail("discovery_response_invalid")
		}
		var page modelPage
		if json.Unmarshal(raw, &page) != nil {
			return seam.ProviderModelList{}, discoveryFail("discovery_response_invalid")
		}
		for _, model := range page.Models {
			rows++
			if rows > maxDiscoveryRows {
				return seam.ProviderModelList{}, discoveryFail("model_inventory_limit_exceeded")
			}
			if !boundedToken(model.Name, 512) || !strings.HasPrefix(model.Name, "models/") || seen[model.Name] || (model.InputTokenLimit != nil && *model.InputTokenLimit < 0) || (model.OutputTokenLimit != nil && *model.OutputTokenLimit < 0) {
				return seam.ProviderModelList{}, discoveryFail("invalid_model_inventory")
			}
			seen[model.Name] = true
			hasGenerate := false
			for _, method := range model.SupportedGenerationMethods {
				if method == "generateContent" {
					hasGenerate = true
				}
			}
			if !hasGenerate {
				tally.methodExcluded(model.Name)
				continue
			}
			methods := append([]string(nil), model.SupportedGenerationMethods...)
			profile := chatProfileFor(model.Name)
			listed := seam.ProviderModel{ID: model.Name, DisplayName: model.DisplayName, Methods: methods, InputTokenLimit: model.InputTokenLimit, OutputTokenLimit: model.OutputTokenLimit, Digest: digestModel(model), RemoteModel: model.Name, RemoteHost: defaultBase, Capabilities: capabilitiesFor(model)}
			listed.UnavailableReason = profile.unavailable
			if listed.UnavailableReason == "" {
				listed.UnavailableReason = profile.note
			}
			tally.record(listed, profile)
			out.Models = append(out.Models, listed)
		}
		if page.NextPageToken == "" {
			tally.log(ctx, out.ProviderRequestID)
			return out, nil
		}
		if !boundedToken(page.NextPageToken, 4096) {
			return seam.ProviderModelList{}, discoveryFail("invalid_discovery_page_token")
		}
		pageToken = page.NextPageToken
	}
}

func discoveryFail(reason string) error { return &DiscoveryError{Reason: reason} }

func DiscoveryReason(err error) (string, bool) {
	var discoveryErr *DiscoveryError
	if errors.As(err, &discoveryErr) {
		return discoveryErr.Reason, true
	}
	return "", false
}

func urlQuery(value string) string {
	return url.QueryEscape(value)
}
