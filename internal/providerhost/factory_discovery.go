package providerhost

import (
	"context"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func anthropicRouteDiscovery(client *http.Client, base string, provider seam.APIKeyProvider) func(context.Context, seam.CredentialHandle) (seam.ProviderModelList, error) {
	return func(ctx context.Context, handle seam.CredentialHandle) (seam.ProviderModelList, error) {
		credential, ok := handle.(seam.HTTPCredentialHandle)
		if !ok || credential == nil {
			return seam.ProviderModelList{}, resourceError("route_http_credential_unavailable")
		}
		return onboardingkey.ListProviderModelsWithCredential(ctx, client, provider, base, credential)
	}
}
