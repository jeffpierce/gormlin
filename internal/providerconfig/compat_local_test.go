package providerconfig

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An OpenAI-compatible host is local only when it is on this computer and its
// account states no price; a localhost proxy that states prices stays metered,
// and a host anywhere else keeps its lane's class whatever it lists. The class
// follows the listing both ways, and a listing not yet read cannot make a
// route that may state prices free.
func TestCompatRequestClassIsLocalOnlyOnThisComputerWithNoPrice(t *testing.T) {
	listingHost := func(base string) CompatSettings {
		return CompatSettings{BaseURL: base, HostKind: compatdialect.KindOpenRouter, PriceSource: compatdialect.PriceListing}
	}
	priced := []seam.ProviderModel{{ID: "a"}, {ID: "b", ListedPrice: &seam.ModelListedPrice{InputPerMillion: "1", OutputPerMillion: "2"}}}
	free := []seam.ProviderModel{{ID: "a"}, {ID: "b"}}
	class := func(s CompatSettings, models []seam.ProviderModel, read bool) CompatClassDecision {
		return CompatRequestClass(BillingMeteredAPI, s, CompatAccountListing(s, models, read))
	}
	for name, c := range map[string]struct {
		settings   CompatSettings
		models     []seam.ProviderModel
		read       bool
		class      string
		host, list string
	}{
		"loopback, no prices":        {listingHost("http://127.0.0.1:1234/v1"), free, true, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		"loopback, prices":           {listingHost("http://localhost:4000/v1"), priced, true, BillingMeteredAPI, CompatHostLoopback, CompatListingPrices},
		"remote, no prices":          {listingHost("https://api.example.com/v1"), free, true, BillingMeteredAPI, CompatHostRemote, CompatListingNoPrices},
		"LAN address, no prices":     {listingHost("http://192.168.1.20:1234/v1"), free, true, BillingMeteredAPI, CompatHostRemote, CompatListingNoPrices},
		"name resolving nowhere":     {listingHost("https://localhost.example.com/v1"), free, true, BillingMeteredAPI, CompatHostRemote, CompatListingNoPrices},
		"127/8, no prices":           {listingHost("http://127.5.6.7:8080/v1"), free, true, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		"::1, no prices":             {listingHost("http://[::1]:8080/v1"), free, true, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		".localhost name, no prices": {listingHost("http://llm.localhost:8080/v1"), free, true, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		// A listing that may state prices, not read yet: metered, never free.
		"loopback, listing not read": {listingHost("http://127.0.0.1:1234/v1"), nil, false, BillingMeteredAPI, CompatHostLoopback, CompatListingNotRead},
		// Settings that settle it need no listing.
		"loopback, unpriced source, not read": {CompatSettings{BaseURL: "http://127.0.0.1:1234/v1", HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceUnpriced},
			nil, false, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		"loopback, custom host reads no listed price": {CompatSettings{BaseURL: "http://127.0.0.1:1234/v1", HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceListing},
			nil, false, BillingLocal, CompatHostLoopback, CompatListingNoPrices},
		"loopback, operator price": {CompatSettings{BaseURL: "http://127.0.0.1:1234/v1", HostKind: compatdialect.KindCustom, PriceSource: compatdialect.PriceOperator,
			OperatorPrice: &OperatorPrice{InputPerMillion: "1", OutputPerMillion: "2"}}, free, true, BillingMeteredAPI, CompatHostLoopback, CompatListingPrices},
	} {
		got := class(c.settings, c.models, c.read)
		if got.Class != c.class || got.HostClass != c.host || got.Listing != c.list || got.Cause == "" {
			t.Errorf("%s: got %+v, want class %s host %s listing %s", name, got, c.class, c.host, c.list)
		}
	}

	// The same localhost port pointed at a paying proxy is metered again, and back.
	local := listingHost("http://127.0.0.1:1234/v1")
	if class(local, free, true).Class != BillingLocal || class(local, priced, true).Class != BillingMeteredAPI || class(local, free, true).Class != BillingLocal {
		t.Fatal("the class must follow what the listing states, both ways")
	}
	// Only a metered lane can become local.
	if d := CompatRequestClass(BillingSubscription, local, CompatListingNoPrices); d.Class != BillingSubscription {
		t.Fatalf("a non-metered lane keeps its class: %+v", d)
	}
	// What configuration accepts as recorded: the lane's class, or local where the rule can give it.
	if !CompatClassPossible(BillingMeteredAPI, local, BillingLocal) || CompatClassPossible(BillingMeteredAPI, listingHost("https://api.example.com/v1"), BillingLocal) ||
		CompatClassPossible(BillingMeteredAPI, CompatSettings{BaseURL: "http://127.0.0.1:1/v1", PriceSource: compatdialect.PriceOperator}, BillingLocal) {
		t.Fatal("local is possible only for a host on this computer whose account can state no price")
	}
}
