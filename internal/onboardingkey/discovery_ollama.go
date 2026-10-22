package onboardingkey

import (
	"context"
	"errors"
	"sync"

	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The common /api/tags shape is decoded by internal/ollamatags. This edge adds
// the route's availability note; it does not remove provider-returned models.

// DecodeOllamaTags decodes one /api/tags body. cloud selects which positive
// destination conflicts this discovery edge can identify. Missing remote
// coordinates remain unknown; later route preflight may use positive show facts.
func DecodeOllamaTags(raw []byte, cloud bool) ([]seam.ProviderModel, error) {
	rows, err := ollamatags.Decode(raw)
	if err != nil {
		if errors.Is(err, ollamatags.ErrLimit) {
			return nil, invalid("inventory_too_large")
		}
		return nil, invalid("inventory_invalid")
	}
	models := make([]seam.ProviderModel, 0, len(rows))
	for _, item := range rows {
		id := item.ID()
		unavailable := ollamaTagUnavailable(cloud, item.RemoteModel, item.RemoteHost)
		if unavailable == "" && hasCapabilities(item.Capabilities) && !hasMethod(item.Capabilities, "completion") {
			unavailable = seam.ChatUnsupportedOllama
		}
		var contextLength *int64
		if item.Details.ContextLength != nil {
			value := *item.Details.ContextLength
			contextLength = &value
		}
		var capabilities *seam.ModelCapabilities
		if modalities := ollamatags.InputModalities(item.Capabilities); modalities != nil {
			capabilities = &seam.ModelCapabilities{InputModalities: modalities}
		}
		models = append(models, seam.ProviderModel{ID: id, DisplayName: item.Name, Digest: item.Digest,
			RemoteModel: item.RemoteModel, RemoteHost: item.RemoteHost, Methods: append([]string(nil), item.Capabilities...),
			InputTokenLimit: contextLength, UnavailableReason: unavailable, Capabilities: capabilities})
	}
	return models, nil
}

// EnrichOllamaModelFacts adds the daemon's /api/show facts to each listed row.
// Metadata refusal leaves capability unknown; caller cancellation fails the
// observation rather than returning a partial inventory.
func EnrichOllamaModelFacts(ctx context.Context, models []seam.ProviderModel,
	show func(context.Context, string) ([]byte, error)) error {
	return EnrichOllamaModelFactsObserved(ctx, models, show, nil)
}

// OllamaShowObserver receives each model's show outcome: the raw body and
// decoded facts, or the failure. It runs on the enrichment workers, so it
// must be safe for concurrent calls; index is the row in models.
type OllamaShowObserver func(index int, raw []byte, facts *ollamatags.ShowFacts, err error)

// EnrichOllamaModelFactsObserved is EnrichOllamaModelFacts with a per-model
// observer, so a caller can log a model whose facts could not be read and
// apply route-specific facts (runtime context, local weights).
func EnrichOllamaModelFactsObserved(ctx context.Context, models []seam.ProviderModel,
	show func(context.Context, string) ([]byte, error), observe OllamaShowObserver) error {
	if show == nil || len(models) == 0 {
		return nil
	}
	workers := len(models)
	if workers > 4 {
		workers = 4
	}
	indices := make(chan int)
	var wait sync.WaitGroup
	wait.Add(workers)
	for worker := 0; worker < workers; worker++ {
		go func() {
			defer wait.Done()
			for index := range indices {
				if ctx.Err() != nil || models[index].UnavailableReason != "" {
					continue
				}
				raw, err := show(ctx, models[index].ID)
				var facts ollamatags.ShowFacts
				if err == nil {
					facts, err = ollamatags.DecodeShow(raw)
				}
				if err != nil {
					// The listing's own capabilities still say whether the
					// model thinks or sees, so one failed show does not erase
					// them (it would claim "no thinking" and refuse images).
					if hasMethod(models[index].Methods, "thinking") || hasMethod(models[index].Methods, "vision") {
						models[index].Capabilities = ollamaModelCapabilities(nil, models[index].Methods)
					}
					if observe != nil {
						observe(index, nil, nil, err)
					}
					continue
				}
				applyOllamaShowFacts(&models[index], facts)
				if observe != nil {
					observe(index, raw, &facts, nil)
				}
			}
		}()
	}
feed:
	for index := range models {
		select {
		case indices <- index:
		case <-ctx.Done():
			break feed
		}
	}
	close(indices)
	wait.Wait()
	return ctx.Err()
}

func applyOllamaShowFacts(model *seam.ProviderModel, facts ollamatags.ShowFacts) {
	if facts.Capabilities != nil {
		model.Methods = append([]string{}, facts.Capabilities...)
		if model.UnavailableReason == "" && !hasMethod(facts.Capabilities, "completion") {
			model.UnavailableReason = seam.ChatUnsupportedOllama
		}
	}
	if facts.Thinking != nil || facts.Capabilities != nil {
		capabilities := ollamaModelCapabilities(facts.Thinking, facts.Capabilities)
		if facts.Capabilities == nil && model.Capabilities != nil {
			// show named no capabilities; keep what /api/tags reported.
			capabilities.InputModalities = model.Capabilities.InputModalities
		}
		model.Capabilities = capabilities
	}
	if facts.ContextLength != nil {
		value := *facts.ContextLength
		model.InputTokenLimit = &value
	}
}

func ollamaModelCapabilities(facts *ollamatags.ThinkingFacts, methods []string) *seam.ModelCapabilities {
	capabilities := &seam.ModelCapabilities{InputModalities: ollamatags.InputModalities(methods)}
	if facts == nil && !hasMethod(methods, "thinking") {
		if methods != nil {
			// Ollama reported this model's capabilities without "thinking":
			// a reported absence, distinct from facts that were never read.
			unsupported := false
			capabilities.Thinking = &seam.ModelThinkingCapability{Supported: &unsupported}
		}
		return capabilities
	}
	capability := &seam.ModelThinkingCapability{}
	if facts == nil {
		// Ollama before the /api/show "thinking" object (witnessed: 0.32.9)
		// reports only the "thinking" capability. Its documented baseline for
		// any thinking-capable model is a boolean think, and omitting think
		// leaves thinking on, so offer Off/On with On as the default rather than
		// an empty, unselectable capability. (Witnessed on 0.32.9 with
		// gemma4: think=false and think=true both answer 200.)
		supported := true
		capability.Supported = &supported
		capability.Values = []seam.ModelThinkingValue{{Type: "boolean", Value: "false"}, {Type: "boolean", Value: "true"}}
		on := seam.ModelThinkingValue{Type: "boolean", Value: "true"}
		capability.Default = &on
	} else {
		capability.Values = append([]seam.ModelThinkingValue(nil), facts.Values...)
		if facts.Default != nil {
			value := *facts.Default
			capability.Default = &value
		}
		for _, value := range facts.Values {
			if value.Type == "string" || value.Value == "true" {
				supported := true
				capability.Supported = &supported
				break
			}
		}
		if capability.Supported == nil && len(facts.Values) > 0 {
			unsupported := false
			capability.Supported = &unsupported
		}
	}
	capabilities.Thinking = capability
	return capabilities
}

func hasCapabilities(values []string) bool { return values != nil }

// ollamaTagUnavailable notes a candidate the matching route could not run. It is
// a note on one candidate, never a readiness claim about the rest.
func ollamaTagUnavailable(cloud bool, remoteModel, remoteHost string) string {
	if cloud {
		// Tags without remote coordinates do not prove local weights. Keep the
		// candidate selectable so /api/show and dispatch can establish facts.
		return ""
	}
	if remoteHost != "" || remoteModel != "" {
		return "ollama: remote_model_prohibited_on_local_route"
	}
	return ""
}
