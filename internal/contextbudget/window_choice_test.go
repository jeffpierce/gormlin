package contextbudget

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const haiku = "claude-haiku-5-5"

func anthropicInput(full bool) WindowInput {
	return WindowInput{RouteTypeID: providerconfig.RouteTypeAnthropicAPIMessages, VendorModelID: haiku,
		Provider: 200_000, ProviderSource: seam.ContextWindowSourceRouteInventory, FullInputWindow: full}
}

// A price line from pricing caps any vendor's API route by default, the full
// window restores the limit, and routes that are not billed per token, or a
// vendor whose pricing has not been read yet, are never capped.
func TestPriceLineCapsEveryVendorsAPIRouteOnly(t *testing.T) {
	installPriceLines(t, fakePriceLines{snapshot: true, lines: map[string]int64{"anthropic/" + haiku: 100_000}})
	got := ResolveWindow(anthropicInput(false))
	if got.Tokens != 100_000 || got.Capped != seam.ContextWindowCappedLongContextPricing || got.ModelLimit != 200_000 || got.PriceTier != 100_000 {
		t.Fatalf("default must compact at the price line: %+v", got)
	}
	if full := ResolveWindow(anthropicInput(true)); full.Tokens != 200_000 || full.Capped != "" || !full.OptIn {
		t.Fatalf("full window must restore the limit: %+v", full)
	}
	sub := anthropicInput(false)
	sub.RouteTypeID = providerconfig.RouteTypeAnthropicSubscriptionMessages
	if w := ResolveWindow(sub); w.Capped != "" || w.Tokens != 200_000 {
		t.Fatalf("a subscription route is not billed per token and stays uncapped: %+v", w)
	}
	SetPriceLineSource(fakePriceLines{snapshot: false, lines: map[string]int64{"anthropic/" + haiku: 100_000}}, nil)
	if w := ResolveWindow(anthropicInput(false)); w.Capped != "" || w.Tokens != 200_000 {
		t.Fatalf("with no pricing snapshot there is no price line: %+v", w)
	}
}

// The conversation's choice wins over the account's switch in both
// directions; the account's switch is only the starting value.
func TestConversationChoiceOverridesTheAccountSwitch(t *testing.T) {
	cases := []struct {
		choice  string
		account bool
		full    bool
		source  string
	}{
		{"", false, false, seam.WindowSourceNone},
		{"", true, true, seam.WindowSourceAccount},
		{seam.WindowChoiceFull, false, true, seam.WindowSourceConversation},
		{seam.WindowChoicePriceLine, true, false, seam.WindowSourceConversation},
	}
	for _, c := range cases {
		settings := &seam.ModelRequestSettings{MaxTokens: 8192}
		general := seam.GeneralSettings{}
		if c.account {
			general.FullInputWindowAccounts = []seam.OpaqueID{"acct"}
		}
		seam.ApplyWindowPolicy(settings, general, "acct", c.choice)
		if settings.FullInputWindow != c.full || settings.FullInputWindowSource != c.source {
			t.Fatalf("choice %q account %v: full=%v source=%q", c.choice, c.account, settings.FullInputWindow, settings.FullInputWindowSource)
		}
	}
}
