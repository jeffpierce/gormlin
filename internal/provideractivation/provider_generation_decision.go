package provideractivation

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providergeneration"
)

type providerGenerationDecision struct {
	reused      int
	reserve     []providergeneration.RouteIdentity
	causes      map[string]string
	reservedIDs map[string]bool
	generations map[string]int
}

func decideProviderGenerations(prior config.Snapshot, desired providerconfig.Desired, plans []credentialauthority.ActivationPlan) providerGenerationDecision {
	decision := providerGenerationDecision{
		causes: make(map[string]string), reservedIDs: make(map[string]bool),
		generations: make(map[string]int, len(desired.Routes)),
	}
	var previous providerconfig.Desired
	previousGenerations := map[string]int{}
	if prior.Config.Providers != nil {
		previous = prior.Config.Providers.Desired
		previousGenerations = prior.Config.Providers.RouteGenerations
	}
	oldRoutes := indexRoutes(previous.Routes)
	oldAccounts, newAccounts := indexAccounts(previous.Accounts), indexAccounts(desired.Accounts)
	oldVendors, newVendors := indexVendors(previous.Vendors), indexVendors(desired.Vendors)
	oldCredentials, newCredentials := indexCredentials(previous.Credentials), indexCredentials(desired.Credentials)
	mutatedReferences := map[string]bool{}
	for _, plan := range plans {
		if providerCredentialMutation(plan) {
			mutatedReferences[plan.Target.ReferenceID] = true
		}
	}

	for _, route := range desired.Routes {
		old, existed := oldRoutes[route.ID]
		generation := previousGenerations[route.ID]
		cause := ""
		oldAccount, oldAccountOK := oldAccounts[route.AccountID]
		newAccount, newAccountOK := newAccounts[route.AccountID]
		oldVendor, oldVendorOK := oldVendors[newAccount.VendorID]
		newVendor, newVendorOK := newVendors[newAccount.VendorID]
		switch {
		case !existed || generation <= 0:
			cause = "new_route"
		case routeTransportChanged(old, route):
			cause = "route_changed"
		case old.AccountID != route.AccountID:
			cause = "route_account_changed"
		case routeCredentialChanged(old, route, oldCredentials, newCredentials):
			cause = "account_credential_changed"
		case mutatedReferences[route.CredentialID]:
			cause = "credential_generation_changed"
		case !oldAccountOK || !newAccountOK || oldAccount.Enabled != newAccount.Enabled:
			cause = "account_enabled_changed"
		case oldAccount.VendorID != newAccount.VendorID:
			cause = "account_vendor_changed"
		case !oldVendorOK || !newVendorOK || oldVendor.Enabled != newVendor.Enabled:
			cause = "vendor_enabled_changed"
		}
		if cause != "" {
			decision.reserve = append(decision.reserve, providergeneration.RouteIdentity{
				RouteInstanceID: route.ID, AccountID: route.AccountID, RouteTypeID: route.TypeID,
			})
			decision.causes[route.ID] = cause
			decision.reservedIDs[route.ID] = true
			continue
		}
		decision.generations[route.ID] = generation
		decision.reused++
	}
	return decision
}

func routeTransportChanged(old, next providerconfig.Route) bool {
	return old.TypeID != next.TypeID || old.Enabled != next.Enabled || !sameRouteSettings(old.Settings, next.Settings)
}

func sameRouteSettings(left, right json.RawMessage) bool {
	canonical := func(raw json.RawMessage) ([]byte, error) {
		if len(raw) == 0 {
			return nil, nil
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		return json.Marshal(value)
	}
	leftJSON, leftErr := canonical(left)
	rightJSON, rightErr := canonical(right)
	return leftErr == nil && rightErr == nil && bytes.Equal(leftJSON, rightJSON)
}

func routeCredentialChanged(old, next providerconfig.Route, oldRefs, nextRefs map[string]providerconfig.CredentialReference) bool {
	if old.CredentialID != next.CredentialID {
		return true
	}
	oldRef, oldOK := oldRefs[old.CredentialID]
	nextRef, nextOK := nextRefs[next.CredentialID]
	if !oldOK || !nextOK || oldRef.AccountID != nextRef.AccountID || oldRef.SourceID != nextRef.SourceID || oldRef.Enabled != nextRef.Enabled {
		return true
	}
	return routeCredentialUseSignature(oldRef, old.ID) != routeCredentialUseSignature(nextRef, next.ID)
}

func routeCredentialUseSignature(reference providerconfig.CredentialReference, routeID string) string {
	uses := []string{}
	for _, use := range reference.Uses {
		if use.RouteID != routeID {
			continue
		}
		modes := make([]string, 0, len(use.Modes))
		for _, mode := range use.Modes {
			modes = append(modes, string(mode))
		}
		sort.Strings(modes)
		uses = append(uses, use.ExpectedCredentialClass+"\x00"+strings.Join(modes, "\x00"))
	}
	sort.Strings(uses)
	return strings.Join(uses, "\x01")
}

func indexRoutes(values []providerconfig.Route) map[string]providerconfig.Route {
	indexed := make(map[string]providerconfig.Route, len(values))
	for _, value := range values {
		indexed[value.ID] = value
	}
	return indexed
}

func indexAccounts(values []providerconfig.Account) map[string]providerconfig.Account {
	indexed := make(map[string]providerconfig.Account, len(values))
	for _, value := range values {
		indexed[value.ID] = value
	}
	return indexed
}

func indexVendors(values []providerconfig.Vendor) map[string]providerconfig.Vendor {
	indexed := make(map[string]providerconfig.Vendor, len(values))
	for _, value := range values {
		indexed[value.ID] = value
	}
	return indexed
}

func indexCredentials(values []providerconfig.CredentialReference) map[string]providerconfig.CredentialReference {
	indexed := make(map[string]providerconfig.CredentialReference, len(values))
	for _, value := range values {
		indexed[value.ID] = value
	}
	return indexed
}
