package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type pageTransport map[string]string

func (p pageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := p[req.URL.String()]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: req}, nil
}

// What a model's page states replaces what the copied tables say. On
// 2026-11-10 the effort catalog listed gpt-6.1-terra as low/medium/high while
// its page stated six levels with medium as the default, and Gormlin did not
// know whether a GPT-6.1 model accepts images.
func TestListedModelTakesItsFactsFromItsPage(t *testing.T) {
	page := "`reasoning.effort` supports `none`, `low`, `medium` (default), `high`, `xhigh`, and `max`.\n\n" +
		"- Input modalities: text, image\n- 1,050,000 context window\n- Maximum input tokens: 922,000\n- 128,000 max output tokens\n\n" +
		"- Prompts with more than 272K input tokens are priced at 2x input and cache rates.\n"
	adapter := &Adapter{client: &http.Client{Transport: pageTransport{
		"https://developers.openai.com/api/docs/models/gpt-9-test-page.md": page}}}
	no := false
	models := []seam.ProviderModel{
		{ID: "gpt-9-test-page-2026-01-02", Capabilities: &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Supported: &no,
			Basis: &seam.ModelEffortBasis{Kind: seam.EffortBasisFamily}}}},
		{ID: "gpt-9-no-page"},
	}
	adapter.attachPublishedFacts(context.Background(), models)

	caps := models[0].Capabilities
	if strings.Join(caps.InputModalities, ",") != "text,image" {
		t.Fatalf("input modalities = %v", caps.InputModalities)
	}
	effort := caps.Effort
	if effort == nil || effort.Basis == nil || effort.Basis.Kind != seam.EffortBasisPublished || effort.Basis.Model != "gpt-9-test-page" ||
		effort.Default != "medium" || len(effort.Levels) != 6 || effort.Supported == nil || !*effort.Supported {
		t.Fatalf("effort = %+v", effort)
	}
	if models[0].OutputTokenLimit == nil || *models[0].OutputTokenLimit != 128_000 {
		t.Fatalf("output limit = %v", models[0].OutputTokenLimit)
	}
	limit, ok := documentedlimits.InputTokenLimit("gpt-9-test-page-2026-01-02")
	if !ok || limit.InputTokens != 922_000 || limit.Derived || limit.PriceTierInputTokens != 272_000 ||
		limit.DocURL != "https://developers.openai.com/api/docs/models/gpt-9-test-page" {
		t.Fatalf("documented limit = %+v, %v", limit, ok)
	}
	// A model with no page keeps what it had: nothing here.
	if models[1].Capabilities != nil || models[1].OutputTokenLimit != nil {
		t.Fatalf("a model with no page gained facts: %+v", models[1])
	}
	if _, ok := documentedlimits.InputTokenLimit("gpt-9-no-page"); ok {
		t.Fatal("a model with no page gained an input limit")
	}
}

type audioDiscoveryCredential struct{}

func (audioDiscoveryCredential) ReferenceID() seam.CredentialReferenceID { return "discovery" }
func (audioDiscoveryCredential) Generation() int64                       { return 1 }
func (audioDiscoveryCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (audioDiscoveryCredential) Apply(*http.Request) error               { return nil }

// Exercise the enrolled route's /v1/models decoder and page enrichment together.
// Only the preview page is available; the other families need the fallback.
func discoveredAudioInventory(t *testing.T) map[string]seam.ProviderModel {
	t.Helper()
	const base = "https://api.openai.com"
	adapter := &Adapter{base: base, client: &http.Client{Transport: pageTransport{
		base + "/v1/models": `{"data":[
			{"id":"gpt-audio"},{"id":"gpt-audio-1.5"},{"id":"gpt-audio-mini-2025-10-06"},
			{"id":"gpt-4o-audio-preview-2024-12-17"},{"id":"gpt-4o-mini-audio-preview"},
			{"id":"gpt-realtime"},{"id":"gpt-4o-mini-transcribe"},{"id":"gpt-4o-mini-tts"},
			{"id":"gpt-audio-realtime"},{"id":"gpt-audio-other"},{"id":"ft:gpt-4o:org:audio:id"}
		]}`,
		"https://developers.openai.com/api/docs/models/gpt-4o-audio-preview.md": "- Input modalities: audio, text",
	}}}
	list, err := adapter.DiscoverModels(t.Context(), audioDiscoveryCredential{})
	if err != nil {
		t.Fatal(err)
	}
	models := make(map[string]seam.ProviderModel)
	for _, model := range list.Models {
		models[model.ID] = model
	}
	return models
}

func TestChatAudioDiscoveryPreservesPageFactsAndNonChatReasons(t *testing.T) {
	models := discoveredAudioInventory(t)
	for id, want := range map[string]string{
		"gpt-audio": "text,audio", "gpt-audio-mini-2025-10-06": "text,audio", "gpt-audio-1.5": "text,audio",
		"gpt-4o-mini-audio-preview": "text,audio", "gpt-4o-audio-preview-2024-12-17": "audio,text",
		"ft:gpt-4o:org:audio:id": "",
	} {
		m, ok := models[id]
		if !ok || m.UnavailableReason != "" || m.Capabilities == nil || strings.Join(m.Capabilities.InputModalities, ",") != want {
			t.Errorf("%s: want chat with inputs %q, got %q, %+v", id, want, m.UnavailableReason, m.Capabilities)
		}
	}
	for id, purpose := range map[string]string{
		"gpt-realtime": "realtime", "gpt-4o-mini-transcribe": "transcription", "gpt-4o-mini-tts": "speech",
		"gpt-audio-realtime": "realtime", "gpt-audio-other": "audio",
	} {
		if got := models[id].UnavailableReason; got != seam.ChatUnsupportedOpenAIPrefix+purpose {
			t.Errorf("%s: want non-chat %s, got %q", id, purpose, got)
		}
	}
}
