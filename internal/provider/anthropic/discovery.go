package anthropic

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DiscoverModels joins the active account lease to the same bounded model
// listing pipe onboarding uses. Only the credential source and route differ:
// both are fixed by the selected account, never by the page's model text.
func (a *Adapter) DiscoverModels(ctx context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
	cred, ok := credential.(seam.HTTPCredentialHandle)
	if !ok || a == nil || a.transport == nil {
		return seam.ProviderModelList{}, fmt.Errorf("anthropic: model listing credential unavailable")
	}
	provider := seam.APIKeyProviderAnthropic
	if cred.AuthClass() == seam.AuthClassSubscriptionOAuth {
		provider = seam.APIKeyProviderAnthropicSubscriptionToken
	}
	listing, err := onboardingkey.ListProviderModelsWithCredential(ctx, a.transport.httpClient,
		provider, a.transport.baseURL, cred)
	if err != nil {
		return seam.ProviderModelList{}, err
	}
	return listing, nil
}
