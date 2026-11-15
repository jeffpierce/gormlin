package providerhost

import (
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provider/compatinfo"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Administrative attempts keep their real command identity, with no invented
// conversation, agent or binding. The ordinary shared store still runs dispatch
// and policy guards and every selected count/time/money ceiling at admission.
func (a *AccountAdmin) probeUsage(snapshot config.Snapshot, route providerconfig.Route, request seam.ProviderAccountUpdate,
	cred seam.HTTPCredentialHandle) (*compatinfo.ProbeUsage, error) {
	if a.resources.Usage == nil {
		return nil, accountError(seam.CodeRouteUnavailable, "account_probe_usage_unavailable")
	}
	payer, _, err := providerconfig.EffectiveRoutePolicy(route, snapshot.Config.Providers.Desired.Bindings)
	if err != nil {
		return nil, accountError(seam.CodeConfigInvalid, "account_probe_payer_unqualified")
	}
	coordinate := seam.RouteModelCoordinate{RouteModelIntent: seam.RouteModelIntent{
		AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID),
		RouteGeneration: snapshot.Config.Providers.RouteGenerations[route.ID], ConfigurationRevision: snapshot.Revision,
		CredentialReference: cred.ReferenceID(), CredentialGeneration: cred.Generation(), BillingLaneID: seam.OpaqueID(payer),
		VendorModelID: request.Model, ExecutionMode: seam.ExecutionModeOrdinary,
	}, ObservationProvenance: seam.RouteModelObservationUnavailable}
	metadata, err := config.RouteModelMetadata(snapshot.Config, coordinate.RouteModelIntent)
	if err != nil {
		return nil, accountError(seam.CodeConfigInvalid, "account_probe_usage_target_unqualified")
	}
	source := ""
	for _, ref := range snapshot.Config.Providers.Desired.Credentials {
		if ref.ID == route.CredentialID {
			source = ref.SourceID
		}
	}
	if source == "" {
		return nil, accountError(seam.CodeConfigInvalid, "account_probe_source_unqualified")
	}
	auth := string(cred.AuthClass())
	attr := seam.UsageAttribution{Purpose: "compatibility_probe", ReplyMaxTokens: 64,
		OperationID: request.CommandID, CommandID: request.CommandID, TraceID: request.CommandID,
		RequestedBinding: coordinate.BindingProjection(), SelectedBinding: coordinate.BindingProjection(), SelectedRouteModel: &coordinate,
		Metadata: metadata, CredentialReferenceID: cred.ReferenceID(), CredentialGeneration: cred.Generation(), CredentialSource: source,
		EffectiveAuthSource: &auth, AuthEvidenceClass: "observed", ConfigRevision: seam.ConfigRevisionString(strconv.FormatUint(snapshot.Revision, 10))}
	if err := config.ValidateUsageBinding(snapshot.Config, attr); err != nil {
		return nil, accountError(seam.CodeConfigInvalid, "account_probe_usage_target_unqualified")
	}
	return &compatinfo.ProbeUsage{Writer: a.resources.Usage, Attribution: attr}, nil
}
