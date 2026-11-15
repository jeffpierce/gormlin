package providermodels

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reply struct {
	Revision            uint64        `json:"configuration_revision"`
	ProviderGraphStatus string        `json:"provider_graph_status"`
	TotalModels         int           `json:"total_models"`
	Offset              int           `json:"offset"`
	Limit               int           `json:"limit"`
	NextOffset          *int          `json:"next_offset,omitempty"`
	PurposeUnknownMatch string        `json:"purpose_unknown_match,omitempty"`
	Accounts            []accountView `json:"accounts"`
}

type accountView struct {
	AccountID string      `json:"account_id"`
	VendorID  string      `json:"vendor_id"`
	Label     string      `json:"label"`
	Shortname string      `json:"shortname"`
	Enabled   bool        `json:"enabled"`
	Routes    []routeView `json:"routes"`

	// FullInputWindow: this account uses a model's full documented input
	// window past its long-context price tier instead of compacting under it.
	FullInputWindow bool `json:"full_input_window,omitempty"`
	// ImageGeneration is present on OpenAI accounts only: whether models on
	// this account may use OpenAI's hosted image generation (Admin > Providers;
	// off by default because generated images bill separately).
	ImageGeneration *bool `json:"image_generation,omitempty"`
}

type routeView struct {
	RouteInstanceID     string               `json:"route_instance_id"`
	RouteTypeID         string               `json:"route_type_id"`
	RouteLabel          string               `json:"label"`
	Enabled             bool                 `json:"enabled"`
	RouteGeneration     int                  `json:"route_generation,omitempty"`
	CredentialReference string               `json:"credential_reference_id,omitempty"`
	BillingLaneID       string               `json:"billing_lane_id,omitempty"`
	ExecutionModes      []seam.ExecutionMode `json:"execution_modes,omitempty"`
	PolicyStatus        string               `json:"policy_status"`
	Listing             listingView          `json:"listing"`
}

type listingView struct {
	Status                string                 `json:"status"`
	Cause                 string                 `json:"cause,omitempty"`
	ObservationProvenance string                 `json:"observation_provenance"`
	ObservedAt            *string                `json:"observed_at,omitempty"`
	ObservationID         string                 `json:"observation_id,omitempty"`
	LatestOutcome         modeldiscovery.Outcome `json:"latest_outcome,omitempty"`
	LatestCause           string                 `json:"latest_cause,omitempty"`
	TotalModels           int                    `json:"total_models"`
	Models                []modelView            `json:"models"`
}

// routeModelChoice contains only stable user selection identity. Runtime and
// observation provenance remain in the sibling listing status; child admission
// resolves current configuration and credential generations itself.
type routeModelChoice struct {
	AccountID       seam.OpaqueID      `json:"account_id"`
	RouteInstanceID seam.OpaqueID      `json:"route_instance_id"`
	RouteTypeID     seam.OpaqueID      `json:"route_type_id"`
	BillingLaneID   seam.OpaqueID      `json:"billing_lane_id"`
	VendorModelID   string             `json:"vendor_model_id"`
	ExecutionMode   seam.ExecutionMode `json:"execution_mode"`
}

func list(ctx context.Context, cfg Config, options listOptions) (reply, error) {
	if cfg.Providers == nil {
		return reply{}, errors.New("provider configuration authority unavailable")
	}
	snapshot, err := cfg.Providers.Read(ctx)
	if err != nil {
		return reply{}, errors.New("provider configuration read failed")
	}
	if options.Limit == 0 {
		options.Limit = defaultPageSize
	}
	if options.PurposeUnknownMatch == "" {
		options.PurposeUnknownMatch = "include"
	}
	out := reply{Revision: snapshot.Revision, ProviderGraphStatus: "unavailable", Accounts: []accountView{}, Offset: options.Offset, Limit: options.Limit}
	if options.Purpose != "" {
		out.PurposeUnknownMatch = options.PurposeUnknownMatch
	}
	state := snapshot.Config.Providers
	if state == nil {
		return out, nil
	}
	out.ProviderGraphStatus = "available"
	shortnames := providerconfig.AccountShortnames(state.Desired)
	accounts := make(map[string]providerconfig.Account, len(state.Desired.Accounts))
	for _, a := range state.Desired.Accounts {
		accounts[a.ID] = a
		view := accountView{AccountID: a.ID, VendorID: a.VendorID,
			Label: a.Label, Shortname: shortnames[a.ID], Enabled: a.Enabled, FullInputWindow: a.FullInputWindow,
			Routes: []routeView{}}
		if a.VendorID == providerconfig.ImageGenerationVendorID {
			images := a.ImageGeneration
			view.ImageGeneration = &images
		}
		out.Accounts = append(out.Accounts, view)
	}
	accountIndex := make(map[string]int, len(out.Accounts))
	for i := range out.Accounts {
		accountIndex[out.Accounts[i].AccountID] = i
	}
	var rows []modelRow
	for _, route := range state.Desired.Routes {
		idx, ok := accountIndex[route.AccountID]
		if !ok {
			continue
		}
		payer, modes, policyErr := providerconfig.EffectiveRoutePolicy(route, state.Desired.Bindings)
		policyStatus := "available"
		if policyErr != nil {
			policyStatus = "unresolved"
		}
		view := routeView{RouteInstanceID: route.ID, RouteTypeID: route.TypeID, RouteLabel: route.Label,
			Enabled: route.Enabled, RouteGeneration: state.RouteGenerations[route.ID],
			CredentialReference: route.CredentialID, BillingLaneID: payer, ExecutionModes: modes,
			PolicyStatus: policyStatus, Listing: listingView{Status: "unavailable", Cause: "not_observed", Models: []modelView{}}}
		accountMatches := textMatch(out.Accounts[idx].AccountID, options.Account) || textMatch(out.Accounts[idx].Label, options.Account) || textMatch(out.Accounts[idx].Shortname, options.Account)
		routeMatches := textMatch(route.ID, options.Route) || textMatch(route.TypeID, options.Route) || textMatch(route.Label, options.Route)
		if !accountMatches || !routeMatches || !textMatch(out.Accounts[idx].VendorID, options.Vendor) {
			continue
		}
		if cfg.Inventory == nil {
			view.Listing.Cause = "inventory_authority_unavailable"
		} else {
			coordinate := modeldiscovery.RouteCoordinate{AccountID: seam.OpaqueID(route.AccountID),
				RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID),
				RouteGeneration: view.RouteGeneration, CredentialReference: seam.CredentialReferenceID(route.CredentialID)}
			observed, readErr := cfg.Inventory.ReadRoute(ctx, snapshot.Revision, coordinate)
			if readErr != nil {
				view.Listing.Cause = discoveryCause(readErr)
			} else {
				view.Listing = listing(observed, route, payer, modes)
			}
		}
		if !out.Accounts[idx].Enabled || !route.Enabled || policyErr != nil {
			for modelIndex := range view.Listing.Models {
				view.Listing.Models[modelIndex].RouteModelChoices = nil
			}
		}
		if !options.FullDetail {
			view.RouteGeneration = 0
			view.CredentialReference = ""
			view.BillingLaneID = ""
			view.ExecutionModes = nil
		}
		all := view.Listing.Models
		view.Listing.TotalModels = len(all)
		view.Listing.Models = []modelView{}
		out.Accounts[idx].Routes = append(out.Accounts[idx].Routes, view)
		for _, model := range all {
			if !textMatch(model.ID, options.Model) && !textMatch(model.DisplayName, options.Model) {
				continue
			}
			known, matches := purposeMatch(model, options.Purpose)
			if options.Purpose != "" && !matches && (known || options.PurposeUnknownMatch == "exclude") {
				continue
			}
			if !options.FullDetail {
				model.Capabilities = nil
				model.Methods = nil
				model.ReleasedAt = nil
				model.CreatedAt = nil
				model.InputTokenLimit = nil
				model.OutputTokenLimit = nil
				model.Digest = ""
				model.RemoteModel = ""
				model.RemoteHost = ""
				// unavailable_reason stays: it says why a row offers no choice.
			}
			rows = append(rows, modelRow{accountIndex: idx, routeID: route.ID, model: model})
		}
	}
	out.TotalModels = len(rows)
	start := options.Offset
	if start > len(rows) {
		start = len(rows)
	}
	end := start + options.Limit
	if end > len(rows) {
		end = len(rows)
	}
	for _, item := range rows[start:end] {
		for ri := range out.Accounts[item.accountIndex].Routes {
			if out.Accounts[item.accountIndex].Routes[ri].RouteInstanceID == item.routeID {
				out.Accounts[item.accountIndex].Routes[ri].Listing.Models = append(out.Accounts[item.accountIndex].Routes[ri].Listing.Models, item.model)
				break
			}
		}
	}
	if end < len(rows) {
		next := end
		out.NextOffset = &next
	}
	return out, nil
}

func discoveryCause(err error) string {
	var discoveryErr *modeldiscovery.Error
	if errors.As(err, &discoveryErr) && discoveryErr.Cause != "" {
		return discoveryErr.Cause
	}
	return "inventory_read_failed"
}

func listing(observed modeldiscovery.RouteSnapshot, route providerconfig.Route, payer string, modes []seam.ExecutionMode) listingView {
	out := listingView{Status: "unavailable", Cause: "not_observed", ObservationProvenance: "unavailable", Models: []modelView{}}
	if observed.LatestAttempt != nil {
		out.LatestOutcome, out.LatestCause = observed.LatestAttempt.Outcome, observed.LatestAttempt.Cause
	}
	last := observed.LastSuccess
	switch {
	case observed.Refreshing:
		out.Status = "refreshing"
		out.Cause = "refresh_in_progress"
	case last == nil:
		if observed.LatestAttempt != nil {
			out.Cause = observed.LatestAttempt.Cause
		}
	case observed.Stale:
		out.Status = "stale"
		out.Cause = "retained_inventory_stale"
	default:
		if len(last.Models) == 0 {
			out.Status = "empty"
		} else {
			out.Status = "current"
		}
		out.Cause = "inventory_observed"
	}
	if last == nil {
		return out
	}
	if last.FinishedAt != nil {
		out.ObservationProvenance = "retained"
	} else {
		out.ObservationProvenance = "unavailable"
	}
	out.ObservationID = string(last.ID)
	if last.FinishedAt != nil {
		at := last.FinishedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
		out.ObservedAt = &at
	}
	for _, model := range last.Models {
		row := modelView{ID: model.ID, DisplayName: model.DisplayName, Line: model.Line, Lifecycle: model.Lifecycle,
			Capabilities: seam.CloneModelCapabilities(model.Capabilities), Methods: append([]string(nil), model.Methods...),
			ReleasedAt: model.ReleasedAt, CreatedAt: model.CreatedAt, InputTokenLimit: model.InputTokenLimit, OutputTokenLimit: model.OutputTokenLimit,
			Digest: model.Digest, RemoteModel: model.RemoteModel, RemoteHost: model.RemoteHost, UnavailableReason: model.UnavailableReason}
		// A model the listing marks unable to chat (an embedder, TTS, image...)
		// is not a chat choice; its unavailable_reason says why.
		chatModes := modes
		if model.ChatUnsupported() {
			chatModes = nil
		}
		for _, mode := range chatModes {
			row.RouteModelChoices = append(row.RouteModelChoices, routeModelChoice{
				AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID),
				RouteTypeID: seam.OpaqueID(route.TypeID), BillingLaneID: seam.OpaqueID(payer),
				VendorModelID: model.ID, ExecutionMode: mode,
			})
		}
		out.Models = append(out.Models, row)
	}
	return out
}
