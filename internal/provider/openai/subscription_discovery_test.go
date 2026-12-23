package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type subscriptionFixtureCredential struct{}

func (subscriptionFixtureCredential) ReferenceID() seam.CredentialReferenceID { return "fixture" }
func (subscriptionFixtureCredential) Generation() int64                       { return 1 }
func (subscriptionFixtureCredential) AuthClass() seam.AuthClass {
	return seam.AuthClassSubscriptionOAuth
}
func (subscriptionFixtureCredential) Apply(r *http.Request) error {
	r.Header.Set("Authorization", "Bearer fixture-token")
	return nil
}

type subscriptionFixtureTransport func(*http.Request) (*http.Response, error)

func (f subscriptionFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubscriptionDiscoverySelectedCredentialAndCatalog(t *testing.T) {
	const body = `{"models":[{"slug":"astra","display_name":"Astra","visibility":"list","context_window":123456,
	"supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"},{"effort":"persistent"}],
	"default_reasoning_level":"medium"},{"slug":"hidden","display_name":"Hidden","visibility":"hide"},{"slug":"sol","display_name":"Sol","visibility":"list"}]}`
	client := &http.Client{Transport: subscriptionFixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != "https://api.openai.com/v1/models" ||
			r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Fatalf("unexpected request: method=%s url=%s auth=%s", r.Method, r.URL, r.Header.Get("Authorization"))
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Request-Id": []string{"fixture-request"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	discoverer, err := NewSubscriptionRouteDiscoverer("https://api.openai.com/v1", client)
	if err != nil {
		t.Fatal(err)
	}
	list, err := discoverer.DiscoverModels(context.Background(), subscriptionFixtureCredential{})
	if err != nil {
		t.Fatal(err)
	}
	if list.ProviderRequestID != "fixture-request" || len(list.Models) != 2 ||
		list.Models[0].ID != "astra" || list.Models[0].DisplayName != "Astra" ||
		list.Models[1].ID != "sol" || list.Models[1].InputTokenLimit != nil ||
		list.Models[1].Capabilities != nil {
		t.Fatalf("wrong inventory: %+v", list)
	}
	first := list.Models[0]
	if first.InputTokenLimit == nil || *first.InputTokenLimit != 123456 ||
		first.Capabilities == nil || first.Capabilities.Effort == nil ||
		first.Capabilities.Effort.Default != "medium" ||
		len(first.Capabilities.Effort.Levels) != 5 || !seam.AdvertisedEffortLevels(first.Capabilities.Effort).Has("xhigh") {
		t.Fatalf("metadata did not carry through: %+v", first)
	}
}

func TestSubscriptionDiscoveryRejectsMissingArray(t *testing.T) {
	if _, err := decodeSubscriptionModels([]byte(`{"data":[{"id":"api-key-model"}]}`)); err == nil {
		t.Fatal("API-key inventory must not decode as an empty subscription catalog")
	}
}

func TestSubscriptionResponsesFiltersUnsupportedDefault(t *testing.T) {
	models, err := decodeSubscriptionModels([]byte(`{"models":[{"visibility":"list","slug":"test","display_name":"Test","default_reasoning_level":"persistent","supported_reasoning_levels":[{"effort":"max"},{"effort":"a_new_level"},{"effort":"ultra"},{"effort":"persistent"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	e := models[0].Capabilities.Effort
	if e.Default != "" || len(e.Levels) != 2 || !seam.AdvertisedEffortLevels(e).Has("max") {
		t.Fatalf("unexpected Responses efforts: %+v", e)
	}
}
