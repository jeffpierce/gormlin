package openai

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Enrolled-route discovery and API-key Verify use the same OpenAI inventory
// request and decoder. This call supplies the active route's leased credential,
// then reads each listed model's published facts (published_facts.go).
func (a *Adapter) DiscoverModels(ctx context.Context, credential seam.CredentialHandle) (seam.ProviderModelList, error) {
	cred, ok := credential.(seam.HTTPCredentialHandle)
	if !ok || cred == nil || a == nil || a.client == nil {
		return seam.ProviderModelList{}, errors.New("openai: HTTP credential required")
	}
	list, err := onboardingkey.ListProviderModelsWithCredential(ctx, a.client,
		seam.APIKeyProviderOpenAI, a.base, cred)
	if err != nil {
		return list, err
	}
	a.attachPublishedFacts(ctx, list.Models)
	return list, nil
}

var _ seam.ProviderModelDiscoverer = (*Adapter)(nil)
