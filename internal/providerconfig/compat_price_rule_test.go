package providerconfig

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

// The registration form mirrors CompatHostOnThisComputer to change its price
// choices as a URL is typed. This table is what both are checked against; the
// form's test reads the same file.
func TestCompatHostOnThisComputerTable(t *testing.T) {
	raw, err := os.ReadFile("testdata/compat_on_this_computer.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			URL            string `json:"url"`
			OnThisComputer bool   `json:"on_this_computer"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil || len(table.Cases) < 40 {
		t.Fatalf("table: %v (%d cases)", err, len(table.Cases))
	}
	for _, c := range table.Cases {
		if got := CompatHostOnThisComputer(c.URL); got != c.OnThisComputer {
			t.Errorf("CompatHostOnThisComputer(%q) = %v, table says %v", c.URL, got, c.OnThisComputer)
		}
	}
}

func compatSaveSettings(base, kind, source string, price *OperatorPrice) CompatSettings {
	return CompatSettings{SchemaVersion: SchemaVersion, BaseURL: base, DisplayName: "Host", HostKind: kind,
		PriceSource: source, OperatorPrice: price, Dialect: compatdialect.Dialect{}.Normalize()}
}

// A host that is not on this computer is saved only with a price: the host's
// listing where Gormlin reads one, or a typed price, 0 included. A host on
// this computer may be saved with none. Settings already saved without a
// price still decode and pass the provider graph's validation, so a profile
// that has one keeps starting.
func TestCompatSaveNeedsAPriceOffThisComputer(t *testing.T) {
	zero := &OperatorPrice{InputPerMillion: "0", OutputPerMillion: "0"}
	for name, c := range map[string]struct {
		settings CompatSettings
		refused  bool
	}{
		"remote, no price":                    {compatSaveSettings("https://api.example.com/v1", compatdialect.KindCustom, compatdialect.PriceUnpriced, nil), true},
		"remote preset, no price":             {compatSaveSettings("https://api.fireworks.ai/inference/v1", compatdialect.KindFireworks, compatdialect.PriceUnpriced, nil), true},
		"remote, listing Gormlin cannot read": {compatSaveSettings("https://api.fireworks.ai/inference/v1", compatdialect.KindFireworks, compatdialect.PriceListing, nil), true},
		"LAN address, no price":               {compatSaveSettings("https://192.168.1.20/v1", compatdialect.KindCustom, compatdialect.PriceUnpriced, nil), true},
		"remote, typed 0":                     {compatSaveSettings("https://api.example.com/v1", compatdialect.KindCustom, compatdialect.PriceOperator, zero), false},
		"remote, OpenRouter listing":          {compatSaveSettings("https://openrouter.ai/api/v1", compatdialect.KindOpenRouter, compatdialect.PriceListing, nil), false},
		"local, no price":                     {compatSaveSettings("http://127.0.0.1:1234/v1", compatdialect.KindCustom, compatdialect.PriceUnpriced, nil), false},
		"local name, no price":                {compatSaveSettings("http://localhost:11434/v1", compatdialect.KindCustom, compatdialect.PriceUnpriced, nil), false},
		"local, listing with no price read":   {compatSaveSettings("http://localhost:11434/v1", compatdialect.KindCustom, compatdialect.PriceListing, nil), false},
	} {
		err := c.settings.ValidateForSave()
		if c.refused != errors.Is(err, ErrCompatPriceRequired) || (!c.refused && err != nil) {
			t.Errorf("%s: ValidateForSave = %v, refused want %v", name, err, c.refused)
		}
		if c.refused != CompatNeedsPrice(c.settings) {
			t.Errorf("%s: CompatNeedsPrice = %v", name, !c.refused)
		}
		raw, _ := json.Marshal(c.settings)
		if _, err := DecodeCompatSettings(raw); err != nil {
			t.Errorf("%s: saved settings must still decode: %v", name, err)
		}
		if err := validateCompatSettings(raw); err != nil {
			t.Errorf("%s: the provider graph must still accept saved settings: %v", name, err)
		}
	}
	if CompatPriceRequiredMessage != "A host that is not on this computer needs a price. Enter one, or 0 if it is free." {
		t.Fatalf("the refusal sentence changed: %q", CompatPriceRequiredMessage)
	}
	// A typed 0 states a price: the account lists prices, and its requests stay metered and valued.
	free := compatSaveSettings("https://api.example.com/v1", compatdialect.KindCustom, compatdialect.PriceOperator, zero)
	if CompatAccountListing(free, nil, false) != CompatListingPrices || CompatRequestClass(BillingMeteredAPI, free, CompatListingPrices).Class != BillingMeteredAPI {
		t.Fatal("a typed price of 0 is a price, not a missing one")
	}
}
