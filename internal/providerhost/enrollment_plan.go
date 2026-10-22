package providerhost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *EnrollmentAdmin) prepareEnrollmentCommand(ctx context.Context, snapshot config.Snapshot, request seam.ProviderEnrollment, endpoint seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	if snapshot.Config.Providers == nil {
		return zero, enrollmentError(seam.CodeRouteUnavailable, "enrollment_requires_normalized_graph")
	}
	routeInfo, ok := enrollmentRouteForRequest(request)
	if !ok {
		return zero, enrollmentError(seam.CodeProtocolUnqualified, "enrollment_route_invalid")
	}
	desired := snapshot.Config.Providers.Desired.DeepCopy()
	if err := checkEnrollmentIDs(ctx, a.db, desired, request); err != nil {
		return zero, err
	}
	installation, executable, err := a.enrollmentNativeInstallation(ctx, routeInfo, request)
	if err != nil {
		return zero, err
	}
	if err := appendEnrollmentEntities(&desired, routeInfo, request, executable, installation); err != nil {
		return zero, err
	}
	prior := snapshot
	command, err := buildNormalizedCommand(ctx, prior, a.resources.Credentials, "", request.CommandID, "gui", &endpoint)
	if err != nil {
		return zero, enrollmentError(seam.CodeRouteUnavailable, "enrollment_historical_plan_unavailable")
	}
	command.Config.Desired = desired
	locator := ""
	if routeInfo.fileSource {
		// Use the exact revision already admitted by EnrollProvider. Reading a
		// later config here would let a source locator drift across the CAS.
		current := snapshot.Config
		if routeInfo.native {
			// One sign-in per Codex account: codex_signin_home.go.
			locator, _, err = codexSignInLocator(ctx, a.resources.Credentials, snapshot, request.AccountID, a.log)
			if err != nil {
				return zero, err
			}
		} else {
			locator = current.ClaudeCredentialsPath
		}
	}
	newPlan, err := enrollmentActivationPlan(desired, routeInfo, request, command.Config.CommandID, locator)
	if err != nil {
		return zero, err
	}
	command.Credentials = append(command.Credentials, newPlan)

	command.GrantRevisions[request.ModelBindingID] = 1
	generations := map[string]int{}
	for id, generation := range snapshot.Config.Providers.RouteGenerations {
		generations[id] = generation
	}
	generations[request.RouteInstanceID] = 1
	if report := desired.Validate(providerconfig.DefaultRegistry()); !report.Valid() {
		return zero, enrollmentError(seam.CodeConfigInvalid, "enrollment_candidate_invalid")
	}
	if tooManyTopologyRows(desired) {
		return zero, enrollmentError(seam.CodeConfigInvalid, "enrollment_topology_capacity")
	}
	if _, _, err = config.ValidateProviderState(config.ProviderState{Desired: desired, RouteGenerations: generations}, providerconfig.DefaultRegistry()); err != nil {
		return zero, enrollmentError(seam.CodeConfigInvalid, "enrollment_candidate_invalid")
	}
	return command, nil
}

func appendEnrollmentEntities(desired *providerconfig.Desired, route enrollmentRoute, request seam.ProviderEnrollment, executableArg ...any) error {
	return appendEnrollmentEntitiesWithBinding(desired, route, request, true, executableArg...)
}

func appendRouteEnrollmentEntities(desired *providerconfig.Desired, route enrollmentRoute, request seam.ProviderEnrollment, executableArg ...any) error {
	return appendEnrollmentEntitiesWithBinding(desired, route, request, false, executableArg...)
}

func appendEnrollmentEntitiesWithBinding(desired *providerconfig.Desired, route enrollmentRoute, request seam.ProviderEnrollment, includeBinding bool, executableArg ...any) error {
	mode := request.ExecutionMode
	if mode == "" {
		mode = seam.ExecutionModeOrdinary
	}
	executable := ""
	var installation providerconfig.NativeInstallation
	if len(executableArg) > 0 {
		executable, _ = executableArg[0].(string)
	}
	if len(executableArg) > 1 {
		installation, _ = executableArg[1].(providerconfig.NativeInstallation)
	}
	vendorFound := false
	for i := range desired.Vendors {
		if desired.Vendors[i].ID == route.descriptor.VendorID {
			if !desired.Vendors[i].Enabled {
				return enrollmentError(seam.CodeConfigConflict, "enrollment_vendor_disabled")
			}
			vendorFound = true
		}
	}
	if !vendorFound {
		desired.Vendors = append(desired.Vendors, providerconfig.Vendor{ID: route.descriptor.VendorID, Label: enrollmentRouteLabel(route), Enabled: true})
	}
	desired.Accounts = append(desired.Accounts, providerconfig.Account{ID: request.AccountID, VendorID: route.descriptor.VendorID, Label: request.AccountLabel, Purpose: request.AccountPurpose, Enabled: true})
	desired.BillingLanes = append(desired.BillingLanes, providerconfig.BillingLane{ID: request.BillingLaneID, Label: request.BillingLaneLabel, IntendedClass: route.descriptor.IntendedBillingClass})
	var settings []byte
	if route.descriptor.Settings == providerconfig.SettingsProcess {
		if executable == "" {
			return enrollmentError(seam.CodeRouteUnavailable, "enrollment_process_unavailable")
		}
		if installation.Kind == "" {
			installation = providerconfig.CodexInstallationForPath(executable)
		}
		settings, _ = json.Marshal(processSettings{SchemaVersion: providerconfig.SchemaVersion, Installation: &installation})
	} else {
		settings, _ = json.Marshal(struct {
			SchemaVersion int    `json:"schema_version"`
			BaseURL       string `json:"base_url"`
		}{providerconfig.SchemaVersion, request.BaseURL})
	}
	desired.Credentials = append(desired.Credentials, providerconfig.CredentialReference{ID: request.CredentialReferenceID, AccountID: request.AccountID, SourceID: request.CredentialSourceID, Enabled: true,
		Uses: []providerconfig.CredentialUse{{RouteID: request.RouteInstanceID, Modes: []seam.ExecutionMode{mode}, ExpectedCredentialClass: route.descriptor.CredentialClass}}})
	desired.Routes = append(desired.Routes, providerconfig.Route{ID: request.RouteInstanceID, AccountID: request.AccountID, TypeID: route.descriptor.ID, CredentialID: request.CredentialReferenceID, BillingLaneID: request.BillingLaneID, Modes: []seam.ExecutionMode{mode}, Label: request.RouteLabel, Enabled: true, Settings: settings})
	if includeBinding {
		desired.Bindings = append(desired.Bindings, providerconfig.Binding{ID: request.ModelBindingID, RouteID: request.RouteInstanceID, VendorModelID: request.VendorModelID, Mode: mode, BillingLaneID: request.BillingLaneID, Label: request.BindingLabel, Enabled: true})
	}
	if includeBinding && len(desired.DisplayOrder) > 0 {
		desired.DisplayOrder = append(desired.DisplayOrder, request.ModelBindingID)
	}
	return nil
}

func enrollmentActivationPlan(desired providerconfig.Desired, route enrollmentRoute, request seam.ProviderEnrollment, commandID seam.OpaqueID, locatorArg ...string) (credentialauthority.ActivationPlan, error) {
	mode := request.ExecutionMode
	if mode == "" {
		mode = seam.ExecutionModeOrdinary
	}
	sourceLocator := ""
	if len(locatorArg) > 0 {
		sourceLocator = locatorArg[0]
	}
	locator := credentialauthority.Locator{Kind: "environment", EnvName: request.EnvironmentName}
	if route.protectedAPI {
		locator = credentialauthority.Locator{Kind: "protected_material", Path: request.CredentialSourceID}
	} else if route.local || route.relay {
		locator = credentialauthority.Locator{Kind: "endpoint", Path: request.BaseURL}
	} else if route.fileSource {
		if sourceLocator == "" || !filepath.IsAbs(sourceLocator) {
			return credentialauthority.ActivationPlan{}, enrollmentError(seam.CodeRouteUnavailable, "enrollment_source_locator_unavailable")
		}
		locator = credentialauthority.Locator{Kind: "file", Path: sourceLocator}
	}
	ref := providerconfig.CredentialReference{ID: request.CredentialReferenceID, AccountID: request.AccountID, SourceID: request.CredentialSourceID, Enabled: true,
		Uses: []providerconfig.CredentialUse{{RouteID: request.RouteInstanceID, Modes: []seam.ExecutionMode{mode}, ExpectedCredentialClass: route.descriptor.CredentialClass}}}
	r := providerconfig.Route{ID: request.RouteInstanceID, AccountID: request.AccountID, TypeID: route.descriptor.ID, CredentialID: request.CredentialReferenceID}
	plan := credentialauthority.ActivationPlan{Target: targetFor(r, ref, ref.Uses[0])}
	plan.Enroll = &credentialauthority.EnrollSourceRequest{CommandID: string(seam.NewOpaqueID()), SourceID: request.CredentialSourceID, AccountID: request.AccountID, Kind: route.sourceKind, Ownership: credentialauthority.OwnershipVendorObserver, Locator: locator}
	plan.Register = &credentialauthority.RegisterReferenceRequest{CommandID: string(seam.NewOpaqueID()), ReferenceID: request.CredentialReferenceID, AccountID: request.AccountID, SourceID: request.CredentialSourceID, Enabled: true,
		Grants: []seam.CredentialGrant{{RouteInstanceID: request.RouteInstanceID, RouteTypeID: route.descriptor.ID, Mode: mode, ExpectedCredentialClass: route.descriptor.CredentialClass}}}
	return plan, nil
}

func checkEnrollmentIDs(ctx context.Context, db *ledger.Ledger, desired providerconfig.Desired, request seam.ProviderEnrollment) error {
	checks := []struct {
		id     string
		values []string
	}{
		{request.AccountID, accountIDs(desired)}, {request.BillingLaneID, laneIDs(desired)}, {request.RouteInstanceID, routeIDs(desired)},
		{request.ModelBindingID, bindingIDs(desired)}, {request.CredentialReferenceID, referenceIDs(desired)}, {request.CredentialSourceID, sourceIDs(desired)},
	}
	for _, check := range checks {
		for _, value := range check.values {
			if value == check.id {
				return enrollmentError(seam.CodeConfigConflict, "enrollment_identity_exists")
			}
		}
	}
	if db == nil {
		return enrollmentError(seam.CodeRouteUnavailable, "enrollment_ledger_unavailable")
	}
	tx, err := db.BeginRead(ctx)
	if err != nil {
		return enrollmentError(seam.CodeLedgerBusy, "enrollment_identity_lookup_unavailable")
	}
	defer tx.Close()
	for _, pair := range [][2]string{{"credential_sources", "source_id"}, {"credential_references", "credential_reference_id"}} {
		var found string
		err = tx.QueryRow(ctx, "SELECT "+pair[1]+" FROM "+pair[0]+" WHERE "+pair[1]+"=?", map[bool]string{true: request.CredentialSourceID, false: request.CredentialReferenceID}[pair[0] == "credential_sources"]).Scan(&found)
		if err == nil {
			return enrollmentError(seam.CodeConfigConflict, "enrollment_identity_exists")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return enrollmentError(seam.CodeLedgerBusy, "enrollment_identity_lookup_unavailable")
		}
	}
	return nil
}

func accountIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.Accounts))
	for _, v := range d.Accounts {
		out = append(out, v.ID)
	}
	return out
}
func laneIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.BillingLanes))
	for _, v := range d.BillingLanes {
		out = append(out, v.ID)
	}
	return out
}
func routeIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.Routes))
	for _, v := range d.Routes {
		out = append(out, v.ID)
	}
	return out
}
func bindingIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.Bindings))
	for _, v := range d.Bindings {
		out = append(out, v.ID)
	}
	return out
}
func referenceIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.Credentials))
	for _, v := range d.Credentials {
		out = append(out, v.ID)
	}
	return out
}
func sourceIDs(d providerconfig.Desired) []string {
	out := make([]string, 0, len(d.Credentials))
	for _, v := range d.Credentials {
		out = append(out, v.SourceID)
	}
	return out
}
