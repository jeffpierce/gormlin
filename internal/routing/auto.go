package routing

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// AutoPoolID is the Auto choice's pool reference (seam.AutoPoolID).
	AutoPoolID = seam.AutoPoolID
	// AutoPoolName is Auto's pool name in receipts and the transcript route label.
	AutoPoolName = "Auto"

	// TierSourcePool is a tier the operator set on a saved pool member, and
	// TierSourcePoolDefault the standard tier an untagged member gets.
	TierSourcePool        = "pool"
	TierSourcePoolDefault = "pool_untagged_standard"

	// Auto's causes when it has no member to offer.
	AutoCauseRouteUnavailable = "auto_route_unavailable"
	AutoCauseNotListed        = "auto_models_not_listed"
	AutoCauseNoChatModels     = "auto_no_chat_models"
	AutoCauseNoTieredModels   = "auto_no_tiered_models"
	AutoCauseTableInvalid     = "auto_tier_table_invalid"

	// Why a listed chat model is not an Auto member.
	ExcludedNoTier      = "no_declared_tier"
	ExcludedUnavailable = "marked_unavailable"
)

// autoTierOrder is Auto's member order: the standard member first, so a turn
// whose tier has no member uses it (+no_tier_member), then quick, then deep.
var autoTierOrder = []PoolTier{TierStandard, TierQuick, TierDeep}

// AutoView is Auto for one account route: at most one member per tier, all on
// that exact account, route, credential reference, payer and mode. Pool has no
// members when Auto cannot route; Cause and Unavailable then say exactly why.
type AutoView struct {
	Pool        Pool            `json:"pool"`
	TierSource  string          `json:"tier_source"`
	Cause       string          `json:"cause,omitempty"`
	Unavailable string          `json:"unavailable,omitempty"`
	Excluded    []AutoExclusion `json:"excluded,omitempty"`
}

// AutoExclusion is a listed chat model Auto leaves out, and why.
type AutoExclusion struct {
	ModelID string `json:"model_id"`
	Reason  string `json:"reason"`
}

func emptyAuto(cause, message string) AutoView {
	return AutoView{Pool: Pool{ID: AutoPoolID, Name: AutoPoolName, OnFailure: OnFailureFail, Members: []Member{}},
		TierSource: catalog.ModelTierSource, Cause: cause, Unavailable: message}
}

// BuildAuto makes Auto's pool from the models one account route lists. route
// is the qualified account route (no model); every member copies it and sets
// only the model, so Auto can never change account or payer. For each tier the
// first row of the declared table the route lists is used; a model the table
// does not name, or one Gormlin marked unavailable on this route, is left out.
func BuildAuto(route seam.RouteModelIntent, observationID seam.OpaqueID, models []seam.ProviderModel) AutoView {
	table, err := catalog.ModelTiers()
	if err != nil {
		return emptyAuto(AutoCauseTableInvalid, "Auto's model tier table could not be read: "+err.Error())
	}
	listed := map[string]seam.ProviderModel{}
	for _, model := range models {
		if !model.ChatUnsupported() {
			listed[model.ID] = model
		}
	}
	view := emptyAuto("", "")
	declared, picked := map[string]bool{}, map[PoolTier]Member{}
	for _, row := range table {
		declared[row.ID] = true
		model, ok := listed[row.ID]
		if !ok {
			continue
		}
		if model.UnavailableReason != "" {
			view.Excluded = append(view.Excluded, AutoExclusion{ModelID: row.ID, Reason: ExcludedUnavailable + ": " + model.UnavailableReason})
			continue
		}
		tier := PoolTier(row.Tier)
		if _, done := picked[tier]; done {
			continue
		}
		member := route
		member.PoolID, member.VendorModelID, member.ObservationID, member.ExplicitUnverified = "", row.ID, observationID, false
		picked[tier] = Member{Route: member, Effort: EffortAuto, Tier: tier}
	}
	var untiered []string
	for id := range listed {
		if !declared[id] {
			untiered = append(untiered, id)
		}
	}
	sort.Strings(untiered)
	for _, id := range untiered {
		view.Excluded = append(view.Excluded, AutoExclusion{ModelID: id, Reason: ExcludedNoTier})
	}
	for _, tier := range autoTierOrder {
		if member, ok := picked[tier]; ok {
			view.Pool.Members = append(view.Pool.Members, member)
		}
	}
	switch {
	case len(listed) == 0:
		view.Cause, view.Unavailable = AutoCauseNoChatModels, "This account route lists no chat models, so Auto has nothing to choose from."
	case len(view.Pool.Members) == 0:
		view.Cause, view.Unavailable = AutoCauseNoTieredModels, fmt.Sprintf(
			"None of the %d chat models this account route lists has a declared tier (%s), so Auto has nothing to choose from.",
			len(listed), catalog.ModelTierSource)
	}
	return view
}

// MemberTierSource names where member i's tier came from, for the receipt.
func MemberTierSource(pool Pool, i int) string {
	switch {
	case pool.ID == AutoPoolID:
		return catalog.ModelTierSource
	case pool.Members[i].Tier == "":
		return TierSourcePoolDefault
	default:
		return TierSourcePool
	}
}
