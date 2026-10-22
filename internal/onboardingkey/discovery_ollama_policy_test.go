package onboardingkey

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOllamaTagAvailabilityBelongsToRoute(t *testing.T) {
	raw := []byte(`{"models":[{"name":"gpt-oss:120b-cloud","remote_model":"gpt-oss:120b","remote_host":"https://ollama.com"},{"name":"local:latest"},{"name":"embedding:latest"}]}`)
	cloud, err := DecodeOllamaTags(raw, true)
	if err != nil || len(cloud) != 3 {
		t.Fatalf("cloud inventory = %v, %v", cloud, err)
	}
	local, err := DecodeOllamaTags(raw, false)
	if err != nil || len(local) != 3 {
		t.Fatalf("local inventory = %v, %v", local, err)
	}
	if cloud[0].UnavailableReason != "" || cloud[1].UnavailableReason != "" ||
		local[0].UnavailableReason == "" || local[1].UnavailableReason != "" {
		t.Fatalf("route availability cloud=%+v local=%+v", cloud, local)
	}
	if cloud[0].Methods != nil || cloud[0].InputTokenLimit != nil || local[2].UnavailableReason != "" {
		t.Fatalf("capability absence was inferred: cloud=%+v local=%+v", cloud, local)
	}
}

func TestOllamaSuffixAloneDoesNotMarkLocalDestination(t *testing.T) {
	raw := []byte(`{"models":[{"name":"deepseek-v4-flash:preview-cloud"},{"name":"gpt-oss:120b-cloud","remote_model":"gpt-oss:120b","remote_host":"https://ollama.com"}]}`)
	models, err := DecodeOllamaTags(raw, false)
	if err != nil || len(models) != 2 {
		t.Fatalf("local inventory = %v, %v", models, err)
	}
	if models[0].UnavailableReason != "" {
		t.Fatalf("name suffix was treated as route evidence: %+v", models[0])
	}
	if models[1].UnavailableReason != "ollama: remote_model_prohibited_on_local_route" {
		t.Fatalf("positive remote destination metadata was not retained: %+v", models[1])
	}
	cloud, err := DecodeOllamaTags(raw, true)
	if err != nil || len(cloud) != 2 {
		t.Fatalf("cloud inventory = %v, %v", cloud, err)
	}
	if cloud[0].UnavailableReason != "" {
		t.Fatalf("missing cloud destination metadata was treated as local weights: %+v", cloud[0])
	}
}

func TestOllamaShowFactsEnrichInventoryWithoutCapabilityAllowlist(t *testing.T) {
	models, err := DecodeOllamaTags([]byte(`{"models":[{"name":"chat:latest"},{"name":"embed:latest"}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	err = EnrichOllamaModelFacts(context.Background(), models, func(_ context.Context, id string) ([]byte, error) {
		if id == "embed:latest" {
			return []byte(`{"capabilities":["embedding"],"model_info":{"qwen3.context_length":40960}}`), nil
		}
		return []byte(`{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":262144}}`), nil
	})
	if err != nil || models[0].UnavailableReason != "" || len(models[0].Methods) != 2 ||
		models[0].InputTokenLimit == nil || *models[0].InputTokenLimit != 262144 ||
		models[1].UnavailableReason != "ollama: chat_completion_unsupported" ||
		len(models[1].Methods) != 1 || models[1].InputTokenLimit == nil || *models[1].InputTokenLimit != 40960 {
		t.Fatalf("show metadata was not projected to inventory: models=%+v err=%v", models, err)
	}
}

func TestOllamaThinkingFactsRetainTypedValuesAndDefault(t *testing.T) {
	models, err := DecodeOllamaTags([]byte(`{"models":[{"name":"qwen3:4b"}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	err = EnrichOllamaModelFacts(context.Background(), models, func(_ context.Context, _ string) ([]byte, error) {
		return []byte(`{"capabilities":["completion","tools","thinking"],"thinking":{"values":[true],"default":true}}`), nil
	})
	if err != nil || models[0].Capabilities == nil || models[0].Capabilities.Thinking == nil ||
		models[0].Capabilities.Thinking.Supported == nil || !*models[0].Capabilities.Thinking.Supported ||
		len(models[0].Capabilities.Thinking.Values) != 1 || models[0].Capabilities.Thinking.Values[0] != (seam.ModelThinkingValue{Type: "boolean", Value: "true"}) ||
		models[0].Capabilities.Thinking.Default == nil || *models[0].Capabilities.Thinking.Default != (seam.ModelThinkingValue{Type: "boolean", Value: "true"}) {
		t.Fatalf("Ollama thinking facts were not retained: model=%+v err=%v", models[0], err)
	}
}

// The composer and the image hydrator read these modalities: a reported
// capability list is a positive text-only or vision fact, an unreported one
// stays unknown so the provider decides.
func TestOllamaVisionCapabilityIsExactModelInputModality(t *testing.T) {
	models, err := DecodeOllamaTags([]byte(`{"models":[{"name":"vision:latest"},{"name":"text:latest"},{"name":"unknown:latest"},{"name":"tagged:latest","capabilities":["completion"]}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	err = EnrichOllamaModelFacts(context.Background(), models, func(_ context.Context, id string) ([]byte, error) {
		switch id {
		case "vision:latest":
			return []byte(`{"capabilities":["completion","vision"]}`), nil
		case "text:latest":
			return []byte(`{"capabilities":["completion"]}`), nil
		case "tagged:latest":
			return nil, errors.New("show failed")
		}
		return []byte(`{}`), nil
	})
	modalities := func(i int) string {
		if models[i].Capabilities == nil {
			return "unknown"
		}
		return strings.Join(models[i].Capabilities.InputModalities, ",")
	}
	// A reported capability list without "thinking" is also a reported absence
	// (Supported false), distinct from facts that were never read.
	if err != nil || modalities(0) != "text,image" || modalities(1) != "text" || modalities(2) != "unknown" || modalities(3) != "text" ||
		models[1].Capabilities.Thinking == nil || models[1].Capabilities.Thinking.Supported == nil || *models[1].Capabilities.Thinking.Supported {
		t.Fatalf("modalities = %q %q %q %q, err=%v; want text,image / text / unknown / text (from tags)",
			modalities(0), modalities(1), modalities(2), modalities(3), err)
	}
}
