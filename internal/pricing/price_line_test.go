package pricing

import (
	"context"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type haikuInventory struct{}

func (haikuInventory) ExactPricingIdentities(context.Context, string) ([]seam.PricingModelIdentity, error) {
	return []seam.PricingModelIdentity{
		{VendorID: "anthropic", VendorModelID: "claude-haiku-5-5", DisplayName: "Claude Haiku 5.5", ObservationID: "obs-haiku",
			DocumentationURL: "https://platform.claude.com/docs/en/about-claude/models/haiku-5-5"},
		{VendorID: "anthropic", VendorModelID: "claude-sonnet-5-5", DisplayName: "Claude Sonnet 5.5", ObservationID: "obs-sonnet",
			DocumentationURL: "https://platform.claude.com/docs/en/about-claude/models/sonnet-5-5"},
	}, nil
}

func storeWithAnthropicFixture(t *testing.T) *Store {
	t.Helper()
	body, err := os.ReadFile("testdata/anthropic_haiku_bands.html")
	if err != nil {
		t.Fatal(err)
	}
	page, err := parseSource(context.Background(), "anthropic", body, nil, haikuInventory{})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := seam.PricingSnapshot{SnapshotID: "snap-anthropic", VendorID: "anthropic", SourceURL: anthropicSourceURL, Currency: "USD"}
	for _, item := range page.rates {
		snapshot.Rates = append(snapshot.Rates, item.rate)
	}
	store := NewStore(nil, nil, haikuInventory{})
	store.mem.addSnapshot(snapshot, seam.PricingStatus{VendorID: "anthropic", State: "available"})
	return store
}

// The price line is the lower band's upper edge from the published rows, and
// the context budget compacts at it by default on the API route, uncapped when
// the conversation chose the full window.
func TestHaikuPriceLineComesFromPublishedRowsAndCapsTheWindow(t *testing.T) {
	store := storeWithAnthropicFixture(t)
	line, ok := store.PriceLine("anthropic", "claude-haiku-5-5")
	if !ok || line.Tokens != 100_000 || line.Basis != seam.PriceLineBasisSnapshot {
		t.Fatalf("haiku price line = %+v, %v", line, ok)
	}
	if _, ok := store.PriceLine("anthropic", "claude-sonnet-5-5"); ok {
		t.Fatal("a model without bands has no price line")
	}
	if store.SnapshotAvailable("gemini") {
		t.Fatal("gemini has no snapshot")
	}
	contextbudget.SetPriceLineSource(store, nil)
	t.Cleanup(func() { contextbudget.SetPriceLineSource(nil, nil) })

	resolve := func(choice string) contextbudget.Window {
		settings := &seam.ModelRequestSettings{}
		seam.ApplyWindowPolicy(settings, seam.GeneralSettings{}, "acct", choice)
		return contextbudget.ResolveWindow(contextbudget.WindowInput{
			RouteTypeID: providerconfig.RouteTypeAnthropicAPIMessages, VendorModelID: "claude-haiku-5-5",
			Provider: 200_000, ProviderSource: seam.ContextWindowSourceRouteInventory, FullInputWindow: settings.FullInputWindow})
	}
	if w := resolve(""); w.Tokens != 100_000 || w.Capped != seam.ContextWindowCappedLongContextPricing || w.ModelLimit != 200_000 {
		t.Fatalf("default: %+v", w)
	}
	if w := resolve(seam.WindowChoiceFull); w.Tokens != 200_000 || w.Capped != "" || !w.OptIn {
		t.Fatalf("full window chosen: %+v", w)
	}
}

// Without a snapshot there is no price line; OpenAI falls back to the
// documented tier when the snapshot has no band for the model.
func TestPriceLineWithoutASnapshotAndTheOpenAIFallback(t *testing.T) {
	store := NewStore(nil, nil, nil)
	if _, ok := store.PriceLine("openai", "gpt-6-luna"); ok {
		t.Fatal("no snapshot, no price line")
	}
	snapshot := bandedSnapshot(t, nil)
	snapshot.SnapshotID = "snap-openai"
	store.mem.addSnapshot(*snapshot, seam.PricingStatus{VendorID: "openai", State: "available"})
	if line, ok := store.PriceLine("openai", "gpt-6-luna"); !ok || line.Tokens != 272_000 {
		t.Fatalf("openai price line = %+v, %v", line, ok)
	}
}
