package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ProviderImportOptions supplies identity and executable values already known
// by the caller. This preview never discovers executables or reads a source.
type ProviderImportOptions struct {
	// SourceIDs is keyed by the authoritative catalog account_id. Values are
	// opaque IDs already allocated by the source authority.
	SourceIDs       map[string]string
	CodexExecutable string
}

// PrivateProviderSourcePlan is intentionally separate from Desired. Locator
// metadata is for the later source authority and must not enter provider JSON.
type PrivateProviderSourcePlan struct {
	SourceID    string
	AccountID   string
	VendorID    string
	Kind        string
	Ownership   string
	LocatorPath string
}

type ProviderImportProvenance struct {
	ConfigRevision       uint64
	BootstrapInputDigest string
}

type ProviderImportPreview struct {
	Desired          providerconfig.Desired
	RouteGenerations map[string]int
	PrivateSources   []PrivateProviderSourcePlan
	SourceRevision   uint64
	Provenance       ProviderImportProvenance
	Validation       providerconfig.ValidationReport
	Holds            []string
}

// ProviderImportError is returned for an unsupported or ambiguous legacy
// binding. Hold is true when the snapshot can be retained but not activated.
type ProviderImportError struct {
	Code      string
	BindingID string
	Reason    string
	Hold      bool
}

func (e *ProviderImportError) Error() string {
	if e == nil {
		return "provider import failed"
	}
	if e.BindingID == "" {
		return fmt.Sprintf("provider import %s: %s", e.Code, e.Reason)
	}
	return fmt.Sprintf("provider import %s for binding %q: %s", e.Code, e.BindingID, e.Reason)
}

type importHTTPSettings struct {
	SchemaVersion int    `json:"schema_version"`
	BaseURL       string `json:"base_url"`
}

// PreviewProviderImport translates the current durable legacy snapshot into
// providerconfig.Desired. It performs no persistence, source enrollment,
// filesystem access, environment lookup, executable discovery, or activation.
func PreviewProviderImport(snapshot Snapshot, options ProviderImportOptions) (ProviderImportPreview, error) {
	preview := ProviderImportPreview{
		Desired:          providerconfig.Desired{SchemaVersion: providerconfig.SchemaVersion},
		RouteGenerations: make(map[string]int),
		PrivateSources:   []PrivateProviderSourcePlan{}, Holds: []string{},
		SourceRevision: snapshot.Revision,
		Provenance:     ProviderImportProvenance{ConfigRevision: snapshot.Revision, BootstrapInputDigest: snapshot.Config.BootstrapInputDigest},
	}
	if snapshot.Revision == 0 {
		return preview, fmt.Errorf("provider import: snapshot revision must be positive")
	}
	if err := validateImportOptions(options); err != nil {
		return preview, err
	}
	if err := validateSourceLocators(snapshot.Config); err != nil {
		return preview, err
	}
	registry := providerconfig.DefaultRegistry()
	catalogBindings, err := catalog.Bindings()
	if err != nil {
		return preview, fmt.Errorf("provider import: load catalog bindings: %w", err)
	}
	byCatalogID := make(map[string]catalog.ModelBinding, len(catalogBindings))
	for _, item := range catalogBindings {
		id := string(item.Coordinate.ModelBindingID)
		if _, exists := byCatalogID[id]; exists {
			return preview, &ProviderImportError{Code: "ambiguous_legacy_binding", BindingID: id, Reason: "embedded catalog repeats the model binding identity", Hold: true}
		}
		byCatalogID[id] = item
	}
	first, err := catalog.FirstBinding()
	if err != nil {
		return preview, err
	}
	fast, err := catalog.FastFollowBinding()
	if err != nil {
		return preview, err
	}
	actualByID := make(map[string]catalog.ModelBinding, len(snapshot.Config.Bindings))
	routeBindingIDs := make(map[string]string, len(snapshot.Config.Bindings))
	for _, binding := range snapshot.Config.Bindings {
		id := string(binding.Coordinate.ModelBindingID)
		if id == "" {
			return preview, &ProviderImportError{Code: "unsupported_legacy_binding", Reason: "snapshot binding has no model_binding_id", Hold: true}
		}
		if _, exists := actualByID[id]; exists {
			return preview, &ProviderImportError{Code: "ambiguous_legacy_binding", BindingID: id, Reason: "snapshot repeats the model binding identity", Hold: true}
		}
		catalogBinding, exists := byCatalogID[id]
		if !exists {
			return preview, &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: id, Reason: "binding is absent from the authoritative embedded catalog", Hold: true}
		}
		if binding.Coordinate.VendorModelID == "" {
			return preview, &ProviderImportError{Code: "model_selection_hold", BindingID: id, Reason: "legacy binding has no selected vendor model", Hold: true}
		}
		if err := exactSelectedTuple(binding, catalogBinding); err != nil {
			return preview, err
		}
		actualByID[id] = binding
		routeID := string(binding.Coordinate.RouteInstanceID)
		if old, exists := routeBindingIDs[routeID]; exists && old != id {
			return preview, &ProviderImportError{Code: "ambiguous_legacy_binding", BindingID: id, Reason: "one route instance is assigned to multiple model bindings", Hold: true}
		}
		routeBindingIDs[routeID] = id
		if binding.Coordinate.RouteGeneration <= 0 {
			return preview, &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: id, Reason: "route generation is not positive in the durable snapshot", Hold: true}
		}
		if old, exists := preview.RouteGenerations[routeID]; exists && old != binding.Coordinate.RouteGeneration {
			return preview, &ProviderImportError{Code: "ambiguous_legacy_binding", BindingID: id, Reason: "one route has conflicting durable generations", Hold: true}
		}
		preview.RouteGenerations[routeID] = binding.Coordinate.RouteGeneration
	}
	for _, required := range []catalog.ModelBinding{first, fast} {
		id := string(required.Coordinate.ModelBindingID)
		if _, exists := actualByID[id]; !exists {
			return preview, &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: id, Reason: "the protected selected tuple is missing from the durable snapshot", Hold: true}
		}
	}

	accounts := make(map[string]catalog.Account)
	sourceAccounts := make(map[string]string)
	vendors := make(map[string]providerconfig.Vendor)
	lanes := make(map[string]providerconfig.BillingLane)
	credentials := make(map[string]providerconfig.CredentialReference)
	routes := make(map[string]providerconfig.Route)
	bindings := make([]providerconfig.Binding, 0, len(snapshot.Config.Bindings))
	for _, legacy := range snapshot.Config.Bindings {
		id := string(legacy.Coordinate.ModelBindingID)
		account, err := catalog.AccountByID(string(legacy.Coordinate.AccountID))
		if err != nil {
			return preview, legacyHold(id, err)
		}
		routeType, err := catalog.RouteTypeByID(string(legacy.Coordinate.RouteTypeID))
		if err != nil {
			return preview, legacyHold(id, err)
		}
		descriptor, ok := registry.Lookup(routeType.RouteTypeID)
		if !ok {
			return preview, legacyHold(id, fmt.Errorf("route descriptor is not registered"))
		}
		if account.VendorID != routeType.VendorID || account.SelectedRouteTypeID != routeType.RouteTypeID || account.SelectedModelBindingID != id {
			return preview, &ProviderImportError{Code: "unsupported_legacy_binding", BindingID: id, Reason: "catalog account and selected route tuple disagree", Hold: true}
		}
		sourceID := options.SourceIDs[account.AccountID]
		if sourceID == "" {
			return preview, fmt.Errorf("provider import: no opaque source ID for catalog account %q", account.AccountID)
		}
		if old, exists := sourceAccounts[sourceID]; exists && old != account.AccountID {
			return preview, &ProviderImportError{Code: "ambiguous_source_reference", BindingID: id, Reason: "one opaque source ID is assigned to multiple accounts", Hold: true}
		}
		sourceAccounts[sourceID] = account.AccountID
		if existing, exists := accounts[account.AccountID]; exists && existing.VendorID != account.VendorID {
			return preview, legacyHold(id, fmt.Errorf("account identity crosses vendors"))
		}
		accounts[account.AccountID] = account
		vendors[account.VendorID] = providerconfig.Vendor{ID: account.VendorID, Label: account.VendorID, Enabled: true}
		if err := addLane(lanes, account, routeType); err != nil {
			return preview, err
		}
		credentialID := string(account.CredentialReferenceID)
		credential := credentials[credentialID]
		if credential.ID == "" {
			credential = providerconfig.CredentialReference{ID: credentialID, AccountID: account.AccountID, SourceID: sourceID, Enabled: true, Uses: []providerconfig.CredentialUse{}}
		} else if credential.AccountID != account.AccountID || credential.SourceID != sourceID {
			return preview, legacyHold(id, fmt.Errorf("credential reference is reused across incompatible accounts or sources"))
		}
		credential.Uses = appendUniqueUse(credential.Uses, providerconfig.CredentialUse{RouteID: string(legacy.Coordinate.RouteInstanceID), Modes: []seam.ExecutionMode{legacy.Coordinate.ExecutionMode}, ExpectedCredentialClass: descriptor.CredentialClass})
		credentials[credentialID] = credential
		settings, err := importSettings(legacy, descriptor, options)
		if err != nil {
			return preview, legacyHold(id, err)
		}
		routeID := string(legacy.Coordinate.RouteInstanceID)
		routes[routeID] = providerconfig.Route{ID: routeID, AccountID: account.AccountID, TypeID: routeType.RouteTypeID, CredentialID: credentialID, Label: routeType.RouteType, Enabled: true, Settings: settings}
		bindings = append(bindings, providerconfig.Binding{ID: id, RouteID: routeID, VendorModelID: legacy.Coordinate.VendorModelID, Mode: legacy.Coordinate.ExecutionMode, BillingLaneID: account.BillingLaneID, Label: account.OperatorLabel, Enabled: !legacy.ModelSelectionHold})
		if legacy.ModelSelectionHold {
			preview.Holds = append(preview.Holds, "model-selection-hold:"+id)
		}
		preview.PrivateSources = appendSourcePlan(preview.PrivateSources, account, sourceID, snapshot.Config)
	}
	preview.Desired.Vendors = vendorValues(vendors)
	preview.Desired.Accounts = accountValues(accounts)
	preview.Desired.BillingLanes = mapLaneValues(lanes)
	preview.Desired.Credentials = mapCredentialValues(credentials)
	preview.Desired.Routes = mapRouteValues(routes)
	preview.Desired.Bindings = bindings
	for _, binding := range snapshot.Config.Bindings {
		preview.Desired.DisplayOrder = append(preview.Desired.DisplayOrder, string(binding.Coordinate.ModelBindingID))
	}
	preview.Validation = preview.Desired.Validate(registry)
	if !preview.Validation.Valid() {
		return preview, firstValidationError(preview.Validation)
	}
	projection, err := CompileProviderProjection(preview.Desired, preview.RouteGenerations)
	if err != nil {
		return preview, fmt.Errorf("provider import coordinate projection: %w", err)
	}
	if err := roundTripProjection(projection, snapshot.Config.Bindings); err != nil {
		return preview, err
	}
	return preview, nil
}

func validateImportOptions(o ProviderImportOptions) error {
	if len(o.SourceIDs) == 0 {
		return fmt.Errorf("provider import: exact opaque SourceIDs are required")
	}
	if strings.TrimSpace(o.CodexExecutable) == "" || !filepath.IsAbs(o.CodexExecutable) {
		return fmt.Errorf("provider import: explicit Codex executable is required")
	}
	if strings.ContainsAny(o.CodexExecutable, "\r\n\x00{}%$") {
		return fmt.Errorf("provider import: Codex executable is not a literal path")
	}
	for accountID, source := range o.SourceIDs {
		if strings.TrimSpace(accountID) == "" || strings.TrimSpace(source) == "" {
			return fmt.Errorf("provider import: source IDs require nonempty account keys and opaque values")
		}
	}
	return nil
}

func validateSourceLocators(cfg Config) error {
	for name, path := range map[string]string{
		"ClaudeCredentialsPath": cfg.ClaudeCredentialsPath,
		"CodexHome":             cfg.CodexHome,
	} {
		if strings.TrimSpace(path) == "" || !filepath.IsAbs(path) {
			return fmt.Errorf("provider import: %s must be an explicit absolute source locator", name)
		}
	}
	return nil
}
