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
