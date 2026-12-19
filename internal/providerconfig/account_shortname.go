package providerconfig

import (
	"fmt"
	"strconv"
	"strings"
)

// Account shortnames. The project lead's 2026-09-21 15:38 ruling: "multiple logins for the
// same path… model drop downs will likely need to be sorted by configured
// accounts, and the user should be able to give their accounts a shortname that
// prefixes a model choice in the chat panel."
//
// Two rules, both here so no surface invents its own:
//   - Nobody has to type one. An account with no explicit shortname gets one
//     DERIVED from machine facts it already has: its vendor and the kind of route
//     it is enrolled on. "Claude · subscription", "Codex", "Ollama · local".
//   - Every account's effective shortname is distinct, so a prefixed model choice
//     names exactly one account. An explicit collision is REFUSED at validation
//     (the operator chose it and must be told); a derived collision — two Claude
//     subscription logins, the case the project lead named — is resolved by a stable ordinal,
//     because refusing it would be refusing the enrollment itself.
//
// This file makes no provider contact and reads no credential. A shortname is
// presentation identity only: it proves nothing about payer, allowance or auth.

// MaxShortnameBytes bounds an explicit shortname. It is short by intent: it
// prefixes a model row in the composer's dropdown.
const MaxShortnameBytes = 48

// accountRouteKind is the human word for a route type's kind, used to build a
// derived shortname. An empty word means the vendor word alone is the shortname:
// Codex is a route, not a lane of a bigger provider the operator distinguishes.
var accountRouteKind = map[string][2]string{
	RouteTypeAnthropicSubscriptionMessages: {"Claude", "subscription"},
	RouteTypeAnthropicAPIMessages:          {"Claude", "API"},
	RouteTypeAnthropicSubscriptionCLI:      {"Claude", "CLI"},
	RouteTypeOpenAISubscriptionAppServer:   {"Codex", ""},
	RouteTypeOpenAISubscriptionResponses:   {"OpenAI", "subscription"},
	RouteTypeOpenAIAPIHTTP:                 {"OpenAI", "API"},
	RouteTypeGeminiAPIGenerateContent:      {"Gemini", "API"},
	RouteTypeOpenAICompatHTTP:              {"Compat", "API"},
	RouteTypeOllamaLocalProxy:              {"Ollama", "local"},
	RouteTypeOllamaSubscriptionLocalRelay:  {"Ollama", "relay"},
	RouteTypeOllamaSubscriptionCloudHTTP:   {"Ollama", "cloud"},
}

// AccountShortnames returns every account's EFFECTIVE shortname, keyed by
// account id: the explicit one when set, the derived one otherwise, with derived
// collisions separated by a stable ordinal. It is the single answer to "what does
// this account call itself?" — the config projection, the composer's dropdown and
// Admin all read it rather than each deriving their own.
func AccountShortnames(d Desired) map[string]string {
	effective := make(map[string]string, len(d.Accounts))
	// Explicit names are placed first and never moved: an operator's own word for
	// an account does not change because another account was enrolled later.
	taken := make(map[string]string, len(d.Accounts))
	for _, account := range d.Accounts {
		name := strings.TrimSpace(account.Shortname)
		if name == "" {
			continue
		}
		effective[account.ID] = name
		taken[strings.ToLower(name)] = account.ID
	}
	for _, account := range d.Accounts {
		if _, ok := effective[account.ID]; ok {
			continue
		}
		base := derivedShortname(d, account)
		name := base
		for ordinal := 2; ; ordinal++ {
			owner, clash := taken[strings.ToLower(name)]
			if !clash || owner == account.ID {
				break
			}
			// The ordinal identifies a configured account/connection. It says
			// nothing about payer or subscription identity.
			name = base + " · connection " + strconv.Itoa(ordinal)
		}
		effective[account.ID] = name
		taken[strings.ToLower(name)] = account.ID
	}
	return effective
}

// derivedShortname builds one account's default from machine facts: the kind of
// route it is enrolled on, else its vendor's label, else its vendor id.
func derivedShortname(d Desired, account Account) string {
	// One Ollama on this computer holds a local route and, when signed in, a
	// cloud relay route on the same account: its name is the word alone, since
	// neither route kind describes the whole account.
	kinds := map[string]bool{}
	for _, route := range d.Routes {
		if route.AccountID == account.ID {
			kinds[route.TypeID] = true
		}
	}
	if kinds[RouteTypeOllamaLocalProxy] && kinds[RouteTypeOllamaSubscriptionLocalRelay] {
		return accountRouteKind[RouteTypeOllamaLocalProxy][0]
	}
	for _, route := range d.Routes {
		if route.AccountID != account.ID {
			continue
		}
		if words, ok := accountRouteKind[route.TypeID]; ok {
			if words[1] == "" {
				return words[0]
			}
			return words[0] + " · " + words[1]
		}
	}
	for _, vendor := range d.Vendors {
		if vendor.ID == account.VendorID && strings.TrimSpace(vendor.Label) != "" {
			return strings.TrimSpace(vendor.Label)
		}
	}
	if account.VendorID != "" {
		return account.VendorID
	}
	return account.ID
}

// RepairGeneratedAccountLabel repairs the exact replacement-character form
// emitted by the old API-key enrollment label generator. It deliberately does
// not rewrite arbitrary operator labels or shortnames.
func RepairGeneratedAccountLabel(d Desired, account Account) (string, bool) {
	for _, vendor := range d.Vendors {
		if vendor.ID != account.VendorID || strings.TrimSpace(vendor.Label) == "" {
			continue
		}
		for _, route := range d.Routes {
			if route.AccountID != account.ID {
				continue
			}
			kind := ""
			switch route.TypeID {
			case RouteTypeAnthropicAPIMessages, RouteTypeOpenAIAPIHTTP, RouteTypeGeminiAPIGenerateContent:
				kind = "API key"
			case RouteTypeAnthropicSubscriptionMessages:
				kind = "subscription"
			}
			if kind == "" || account.Label != strings.TrimSpace(vendor.Label)+" � "+kind {
				continue
			}
			return strings.TrimSpace(vendor.Label) + " · " + kind, true
		}
	}
	return account.Label, false
}

// validateAccountShortnames refuses an explicit shortname that is unusable as a
// prefix or that another account already answers to. Case-insensitive, because
// two accounts whose shortnames differ only in case would read as one name in a
// dropdown. A derived name is never refused here: AccountShortnames separates
// those, and refusing one would refuse the enrollment that produced it.
func validateAccountShortnames(r *ValidationReport, d Desired) {
	owners := make(map[string]int, len(d.Accounts))
	for i, account := range d.Accounts {
		if account.Shortname == "" {
			continue
		}
		path := fmt.Sprintf("accounts[%d].shortname", i)
		if strings.TrimSpace(account.Shortname) != account.Shortname {
			r.errorf(ErrorSchema, path, "account shortname must not begin or end with whitespace")
			continue
		}
		if err := boundedDisplayText(account.Shortname, path, MaxShortnameBytes); err != nil {
			r.error(ErrorSchema, path, err)
			continue
		}
		key := strings.ToLower(account.Shortname)
		if first, exists := owners[key]; exists {
			r.errorf(ErrorDuplicateID, path,
				"account shortname %q is already used by accounts[%d]; a shortname names exactly one account",
				account.Shortname, first)
			continue
		}
		owners[key] = i
	}
}
