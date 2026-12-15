package providerhost

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Ollama listing half of source models. One bounded
// read-only listing of /api/tags against either the host-observed loopback daemon or the fixed
// cloud origin, with proxies and redirects disabled. No inference request, no
// completion, no other endpoint. A bearer credential is placed on the request
// and nowhere else: it is not logged, digested, or returned.

// sourceModelsCloudOrigin is the only non-loopback Ollama origin this command
// may contact. It is never taken from a page.
const sourceModelsCloudOrigin = "https://ollama.com"

const sourceModelsBodyLimit = 8 << 20

// sourceModelsListingError carries a closed cause out of a listing attempt. Its
// text is a cause name, never provider text and never credential material.
type sourceModelsListingError struct{ cause seam.SourceModelsCause }

func (e *sourceModelsListingError) Error() string { return string(e.cause) }

func listingFailure(cause seam.SourceModelsCause) error {
	return &sourceModelsListingError{cause: cause}
}

// listOllamaModels is the default OllamaModelLister. endpoint must be one the
// host itself observed or the fixed cloud origin; anything else is unsupported.
func listOllamaModels(ctx context.Context, endpoint, credential string, cloud bool) ([]seam.ProviderModel, error) {
	loopback := ollamaLoopbackEndpoint(endpoint)
	cloudOrigin := endpoint == sourceModelsCloudOrigin
	if (!loopback && !cloudOrigin) || (cloud && !loopback && !cloudOrigin) || (!cloud && !loopback) {
		return nil, listingFailure(seam.SourceModelsCauseUnsupported)
	}
	if cloudOrigin && credential == "" {
		return nil, listingFailure(seam.SourceModelsCauseCredentialAbsent)
	}
	if loopback && credential != "" {
		return nil, listingFailure(seam.SourceModelsCauseUnsupported)
	}
	target, err := url.Parse(endpoint + "/api/tags")
	if err != nil {
		return nil, listingFailure(seam.SourceModelsCauseUnsupported)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, listingFailure(seam.SourceModelsCauseUnsupported)
	}
	request.Header.Set("Accept", "application/json")
	if credential != "" {
		request.Header.Set("Authorization", "Bearer "+credential)
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	read := readhttp.Do
	if loopback {
		read = readhttp.DoObserved
	}
	response, err := read(client, request, "ollama.models")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, listingFailure(seam.SourceModelsCauseProviderUnavailable)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, listingFailure(seam.SourceModelsCauseCredentialRejected)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, listingFailure(seam.SourceModelsCauseProviderUnavailable)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, sourceModelsBodyLimit+1))
	if err != nil {
		// A slow /api/tags body that broke off or ran out of budget is an
		// unavailable daemon, not an invalid inventory.
		return nil, listingFailure(seam.SourceModelsCauseProviderUnavailable)
	}
	if len(raw) > sourceModelsBodyLimit {
		return nil, listingFailure(seam.SourceModelsCauseInventoryInvalid)
	}
	models, err := decodeOllamaTags(raw, cloud)
	if err != nil {
		return nil, err
	}
	err = onboardingkey.EnrichOllamaModelFacts(ctx, models, func(showCtx context.Context, modelID string) ([]byte, error) {
		body, _ := json.Marshal(map[string]string{"model": modelID})
		request, requestErr := http.NewRequestWithContext(showCtx, http.MethodPost, endpoint+"/api/show", bytes.NewReader(body))
		if requestErr != nil {
			return nil, requestErr
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json")
		if credential != "" {
			request.Header.Set("Authorization", "Bearer "+credential)
		}
		response, requestErr := client.Do(request)
		if requestErr != nil {
			return nil, requestErr
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return nil, listingFailure(seam.SourceModelsCauseProviderUnavailable)
		}
		showRaw, readErr := io.ReadAll(io.LimitReader(response.Body, sourceModelsBodyLimit+1))
		if readErr != nil || len(showRaw) > sourceModelsBodyLimit {
			return nil, listingFailure(seam.SourceModelsCauseInventoryInvalid)
		}
		return showRaw, nil
	})
	if err != nil {
		return nil, listingFailure(sourceModelsCause(ctx, err))
	}
	return models, nil
}

func ollamaLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	host := u.Hostname()
	parsed := net.ParseIP(host)
	return strings.EqualFold(host, "localhost") || parsed != nil && parsed.IsLoopback()
}

// decodeOllamaTags uses the same internal/ollamatags decoder as activated and
// local onboarding discovery, via onboardingkey's cloud/local availability
// projection. A truncated, duplicated, or oversized listing is never returned
// as an authoritative short list; any decode error maps to inventory-invalid.
func decodeOllamaTags(raw []byte, cloud bool) ([]seam.ProviderModel, error) {
	models, err := onboardingkey.DecodeOllamaTags(raw, cloud)
	if err != nil {
		return nil, listingFailure(seam.SourceModelsCauseInventoryInvalid)
	}
	return models, nil
}
