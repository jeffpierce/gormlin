package providerhost

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sort"

	productcatalog "github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Import route/account/payer intent, never configured model bindings. The old
// selected models remain in their durable historical config/conversation rows.
func legacyProviderDesired(snapshot config.Snapshot, executable string) (providerconfig.Desired, error) {
	d := providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion}
	vendors := map[string]providerconfig.Vendor{}
	accounts := map[string]providerconfig.Account{}
	lanes := map[string]providerconfig.BillingLane{}
	refs := map[string]providerconfig.CredentialReference{}
	routes := map[string]providerconfig.Route{}
	registry := providerconfig.DefaultRegistry()
	for _, binding := range snapshot.Config.Bindings {
		c := binding.Coordinate
		account, accountErr := productcatalog.AccountByID(string(c.AccountID))
		descriptor, known := registry.Lookup(string(c.RouteTypeID))
		if accountErr != nil || !known || account.VendorID != descriptor.VendorID || c.AccountID == "" || c.RouteInstanceID == "" {
			return d, startupError(seam.CodeConfigInvalid, "legacy_account_payer_identity_unavailable", "The legacy account or payer identity could not be resolved.")
		}
		kind, _ := legacySourceLocation(snapshot.Config, string(c.RouteTypeID))
		sourceID := legacySourceID(snapshot.Config.DataRoot, account.AccountID, kind)
		vendors[account.VendorID] = providerconfig.Vendor{ID: account.VendorID, Label: account.VendorID, Enabled: true}
		accounts[account.AccountID] = providerconfig.Account{ID: account.AccountID, VendorID: account.VendorID, Label: account.OperatorLabel, Enabled: true}
		lane := providerconfig.BillingLane{ID: account.BillingLaneID, Label: account.BillingLaneID, IntendedClass: descriptor.IntendedBillingClass}
		if old, ok := lanes[lane.ID]; ok && old.IntendedClass != lane.IntendedClass {
			return d, startupError(seam.CodeConfigInvalid, "legacy_payer_identity_conflict", "Legacy routes disagree about their payer class.")
		}
		lanes[lane.ID] = lane
		refID := string(account.CredentialReferenceID)
		ref := refs[refID]
		if ref.ID == "" {
			ref = providerconfig.CredentialReference{ID: refID, AccountID: account.AccountID, SourceID: sourceID, Enabled: true}
		}
		if ref.AccountID != account.AccountID || ref.SourceID != sourceID {
			return d, startupError(seam.CodeConfigInvalid, "legacy_credential_identity_conflict", "Legacy routes disagree about their credential owner.")
		}
		routeID := string(c.RouteInstanceID)
		route := routes[routeID]
		if route.ID == "" {
			settings := map[string]any{"schema_version": 1}
			if descriptor.Settings == providerconfig.SettingsProcess {
				if executable == "" {
					settings["executable"] = "" // Unresolved legacy placeholder, filled by adoption.
				} else {
					settings["installation"] = providerconfig.CodexInstallationForPath(executable)
				}
			} else {
				switch descriptor.VendorID {
				case seam.ProviderVendorAnthropic:
					settings["base_url"] = "https://api.anthropic.com"
				case seam.ProviderVendorOpenAI:
					settings["base_url"] = "https://api.openai.com"
				default:
					settings["base_url"] = ""
				}
			}
			raw, _ := json.Marshal(settings)
			route = providerconfig.Route{ID: routeID, AccountID: account.AccountID, TypeID: string(c.RouteTypeID), CredentialID: refID,
				BillingLaneID: lane.ID, Label: descriptor.Name, Enabled: true, Settings: raw}
		}
		if route.AccountID != account.AccountID || route.CredentialID != refID || route.TypeID != string(c.RouteTypeID) || route.BillingLaneID != lane.ID {
			return d, startupError(seam.CodeConfigInvalid, "legacy_route_identity_conflict", "Legacy route identities disagree.")
		}
		mode := c.ExecutionMode
		if !mode.Valid() {
			mode = account.RequiredMode
		}
		if !descriptor.Allows(mode) {
			return d, startupError(seam.CodeConfigInvalid, "legacy_route_mode_unavailable", "The legacy execution mode could not be resolved.")
		}
		exists := false
		for _, old := range route.Modes {
			if old == mode {
				exists = true
			}
		}
		if !exists {
			route.Modes = append(route.Modes, mode)
			ref.Uses = append(ref.Uses, providerconfig.CredentialUse{RouteID: routeID, Modes: []seam.ExecutionMode{mode}, ExpectedCredentialClass: descriptor.CredentialClass})
		}
		routes[routeID], refs[refID] = route, ref
	}
	for _, v := range vendors {
		d.Vendors = append(d.Vendors, v)
	}
	for _, a := range accounts {
		d.Accounts = append(d.Accounts, a)
	}
	for _, l := range lanes {
		d.BillingLanes = append(d.BillingLanes, l)
	}
	for _, r := range refs {
		d.Credentials = append(d.Credentials, r)
	}
	for _, r := range routes {
		d.Routes = append(d.Routes, r)
	}
	sort.Slice(d.Vendors, func(i, j int) bool { return d.Vendors[i].ID < d.Vendors[j].ID })
	sort.Slice(d.Accounts, func(i, j int) bool { return d.Accounts[i].ID < d.Accounts[j].ID })
	sort.Slice(d.BillingLanes, func(i, j int) bool { return d.BillingLanes[i].ID < d.BillingLanes[j].ID })
	sort.Slice(d.Credentials, func(i, j int) bool { return d.Credentials[i].ID < d.Credentials[j].ID })
	sort.Slice(d.Routes, func(i, j int) bool { return d.Routes[i].ID < d.Routes[j].ID })
	return d, nil
}

func legacySourceID(root, account, kind string) string {
	digest := sha256.Sum256([]byte(root + "\x00" + account + "\x00" + kind))
	return "legacy-source-" + hex.EncodeToString(digest[:16])
}

// Prune only obsolete binding-scoped ceilings whose identity is being removed,
// as PROV-I17 permits. Their historical durable receipts remain intact.
func legacyRequestLimits(snapshot config.Snapshot) *[]seam.RequestLimitRule {
	out := []seam.RequestLimitRule{}
	removed := 0
	for _, rule := range snapshot.Config.RequestLimits {
		if rule.Scope.ModelBindingID != "" {
			removed++
			continue
		}
		out = append(out, rule)
	}
	if removed > 0 {
		slog.Warn("legacy binding limits retired", "module", "providerhost", "configuration_revision", snapshot.Revision, "count", removed)
	}
	return &out
}
