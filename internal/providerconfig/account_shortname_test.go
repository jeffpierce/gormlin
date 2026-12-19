package providerconfig

// Value-level cover for account shortnames: every account gets one without
// anybody typing it, an operator's own word wins, and one shortname always names
// exactly one account.

import (
	"strings"
	"testing"
)

func shortnameGraph(routes ...Route) Desired {
	desired := Desired{SchemaVersion: SchemaVersion,
		Vendors: []Vendor{{ID: "anthropic", Label: "Anthropic", Enabled: true},
			{ID: "openai", Label: "OpenAI", Enabled: true}}}
	for _, route := range routes {
		desired.Accounts = append(desired.Accounts, Account{ID: route.AccountID, VendorID: "anthropic",
			Label: "Account " + route.AccountID, Enabled: true})
		desired.Routes = append(desired.Routes, route)
	}
	return desired
}

func route(accountID, routeTypeID string) Route {
	return Route{ID: "route-" + accountID, AccountID: accountID, TypeID: routeTypeID,
		CredentialID: "cred-" + accountID, Enabled: true}
}

func TestDerivedShortnamesNameTheRouteKind(t *testing.T) {
	want := map[string]string{
		RouteTypeAnthropicSubscriptionMessages: "Claude · subscription",
		RouteTypeAnthropicAPIMessages:          "Claude · API",
		RouteTypeOpenAISubscriptionAppServer:   "Codex",
		RouteTypeOpenAISubscriptionResponses:   "OpenAI · subscription",
		RouteTypeOpenAIAPIHTTP:                 "OpenAI · API",
		RouteTypeGeminiAPIGenerateContent:      "Gemini · API",
		RouteTypeOllamaLocalProxy:              "Ollama · local",
		RouteTypeOllamaSubscriptionLocalRelay:  "Ollama · relay",
		RouteTypeOllamaSubscriptionCloudHTTP:   "Ollama · cloud",
	}
	for routeTypeID, expected := range want {
		desired := shortnameGraph(route("acct-1", routeTypeID))
		if got := AccountShortnames(desired)["acct-1"]; got != expected {
			t.Fatalf("%s derived %q, want %q", routeTypeID, got, expected)
		}
	}
}

// The project lead's case, 2026-09-21 15:38: "multiple logins for the same path". Both
// accounts get a usable, distinct name and neither enrollment is refused.
func TestTwoLoginsOnTheSamePathGetDistinctDerivedShortnames(t *testing.T) {
	desired := shortnameGraph(route("acct-1", RouteTypeAnthropicSubscriptionMessages),
		route("acct-2", RouteTypeAnthropicSubscriptionMessages),
		route("acct-3", RouteTypeAnthropicSubscriptionMessages))
	names := AccountShortnames(desired)
	if names["acct-1"] != "Claude · subscription" || names["acct-2"] != "Claude · subscription · connection 2" ||
		names["acct-3"] != "Claude · subscription · connection 3" {
		t.Fatalf("derived names collided or drifted: %v", names)
	}
}

// An explicit name is placed first and does not move when a later account
// derives onto the same word.
func TestExplicitShortnameKeepsItsWordAndMovesTheDerivedOne(t *testing.T) {
	desired := shortnameGraph(route("acct-1", RouteTypeAnthropicSubscriptionMessages),
		route("acct-2", RouteTypeAnthropicSubscriptionMessages))
	desired.Accounts[1].Shortname = "Claude · subscription"
	names := AccountShortnames(desired)
	if names["acct-2"] != "Claude · subscription" {
		t.Fatalf("the operator's own word moved: %v", names)
	}
	if names["acct-1"] != "Claude · subscription · connection 2" {
		t.Fatalf("the derived name did not step aside: %v", names)
	}
}

func TestWorkShortnameAsAPrefixIsAcceptedAndUnique(t *testing.T) {
	desired := shortnameGraph(route("acct-1", RouteTypeAnthropicSubscriptionMessages),
		route("acct-2", RouteTypeAnthropicSubscriptionMessages))
	desired.Accounts[0].Shortname = "work"
	desired.Accounts[1].Shortname = "home"
	report := ValidateWithOptions(desired, DefaultRegistry(), ValidationOptions{})
	for _, err := range report.Errors {
		if strings.Contains(err.Path, "shortname") {
			t.Fatalf("a valid pair of shortnames was refused: %+v", err)
		}
	}
	names := AccountShortnames(desired)
	if names["acct-1"] != "work" || names["acct-2"] != "home" {
		t.Fatalf("explicit names not used: %v", names)
	}
}

// One shortname names one account. A second account claiming it is refused, and
// case is not a difference: "Work" and "work" read as one name in a dropdown.
func TestDuplicateExplicitShortnameIsRefusedIgnoringCase(t *testing.T) {
	for _, second := range []string{"work", "WORK", "Work"} {
		desired := shortnameGraph(route("acct-1", RouteTypeAnthropicSubscriptionMessages),
			route("acct-2", RouteTypeAnthropicAPIMessages))
		desired.Accounts[0].Shortname = "work"
		desired.Accounts[1].Shortname = second
		report := ValidateWithOptions(desired, DefaultRegistry(), ValidationOptions{})
		found := false
		for _, err := range report.Errors {
			if strings.Contains(err.Path, "shortname") && err.Code == ErrorDuplicateID {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q was not refused as a duplicate: %+v", second, report.Errors)
		}
	}
}

func TestUnusableShortnamesAreRefused(t *testing.T) {
	for name, value := range map[string]string{
		"leading space":  " work",
		"trailing space": "work ",
		"control byte":   "wo\x07rk",
		"too long":       strings.Repeat("w", MaxShortnameBytes+1),
	} {
		desired := shortnameGraph(route("acct-1", RouteTypeAnthropicSubscriptionMessages))
		desired.Accounts[0].Shortname = value
		report := ValidateWithOptions(desired, DefaultRegistry(), ValidationOptions{})
		found := false
		for _, err := range report.Errors {
			if strings.Contains(err.Path, "shortname") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s was accepted: %+v", name, report.Errors)
		}
	}
}

// An account with no route falls back to its vendor's label, then its vendor id:
// no account is ever nameless, and nothing is invented that is not in the graph.
func TestAccountWithoutARouteFallsBackToItsVendor(t *testing.T) {
	desired := Desired{SchemaVersion: SchemaVersion,
		Vendors:  []Vendor{{ID: "anthropic", Label: "Anthropic", Enabled: true}},
		Accounts: []Account{{ID: "acct-1", VendorID: "anthropic", Enabled: true}, {ID: "acct-2", VendorID: "mystery", Enabled: true}}}
	names := AccountShortnames(desired)
	if names["acct-1"] != "Anthropic" || names["acct-2"] != "mystery" {
		t.Fatalf("vendor fallback wrong: %v", names)
	}
}
