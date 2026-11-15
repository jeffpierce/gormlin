package onboardingkey

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func discoverAnthropicPages(ctx context.Context, client *http.Client, provider seam.APIKeyProvider,
	origin string, apply func(*http.Request) error) (seam.ProviderModelList, error) {
	endpoint, err := url.Parse(strings.TrimRight(origin, "/") + providerListPath[provider])
	if err != nil {
		return seam.ProviderModelList{}, invalid("request_build_failed")
	}
	var models []seam.ProviderModel
	seenCursors := make(map[string]struct{})
	afterID := ""
	requestID := ""
	for pageCount := 0; ; pageCount++ {
		if pageCount >= 64 {
			return seam.ProviderModelList{}, invalid("inventory_limit_exceeded")
		}
		target := *endpoint
		if afterID != "" {
			query := target.Query()
			query.Set("after_id", afterID)
			target.RawQuery = query.Encode()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return seam.ProviderModelList{}, invalid("request_build_failed")
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", AnthropicVersionHeader)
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
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			resp.Body.Close()
			return seam.ProviderModelList{}, invalid("credential_rejected")
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			return seam.ProviderModelList{}, unavailableStatus(resp.StatusCode)
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryBody+1))
		_ = resp.Body.Close()
		if readErr != nil || len(raw) > maxDiscoveryBody {
			return seam.ProviderModelList{}, invalid("inventory_too_large")
		}
		page, err := decodeAnthropicPage(raw)
		if err != nil {
			return seam.ProviderModelList{}, err
		}
		if requestID == "" {
			requestID = resp.Header.Get("request-id")
		}
		if len(models)+len(page.Models) > seam.ProviderModelLimit {
			return seam.ProviderModelList{}, invalid("inventory_limit_exceeded")
		}
		models = append(models, page.Models...)
		if !page.HasMore {
			break
		}
		if page.LastID == "" || page.LastID == afterID {
			return seam.ProviderModelList{}, invalid("inventory_invalid")
		}
		if _, repeated := seenCursors[page.LastID]; repeated {
			return seam.ProviderModelList{}, invalid("inventory_invalid")
		}
		seenCursors[page.LastID] = struct{}{}
		afterID = page.LastID
	}
	return seam.ProviderModelList{Models: models, ProviderRequestID: requestID}, nil
}
