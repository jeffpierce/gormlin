package openai

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/provider/openai/modelpage"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Enrolled-route discovery and API-key Verify use the same OpenAI inventory
// request and decoder. This call supplies the active route's leased credential.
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

// attachPublishedFacts gives each listed model the input modalities its
// OpenAI model page states. /v1/models reports none, and without them Gormlin
// could only say it did not know whether a model accepts images. The pages
// are public and fetched over the route's own transport; the account's
// credential is applied only to the listing request above, so none is sent to
// the documentation host. A model whose page was not read keeps no
// modalities, and the count and a sample of causes are logged.
func (a *Adapter) attachPublishedFacts(ctx context.Context, models []seam.ProviderModel) {
	ids := make([]string, len(models))
	for i := range models {
		ids[i] = models[i].ID
	}
	facts, causes := modelpage.Read(ctx, a.client, ids)
	images := 0
	for i := range models {
		found, ok := facts[models[i].ID]
		if !ok || len(found.InputModalities) == 0 {
			continue
		}
		if models[i].Capabilities == nil {
			models[i].Capabilities = &seam.ModelCapabilities{}
		}
		models[i].Capabilities.InputModalities = found.InputModalities
		if slices.Contains(found.InputModalities, "image") {
			images++
		}
	}
	sample := make([]string, 0, 8)
	for id, cause := range causes {
		if len(sample) == cap(sample) {
			break
		}
		sample = append(sample, id+": "+cause)
	}
	sort.Strings(sample)
	log := a.log
	if log == nil {
		log = slog.Default()
	}
	log.Info("openai model pages read", "module", "provider.openai", "receipt", true, "models", len(models),
		"pages_read", len(facts), "accept_images", images, "not_read", len(causes), "not_read_sample", sample)
}

var _ seam.ProviderModelDiscoverer = (*Adapter)(nil)
