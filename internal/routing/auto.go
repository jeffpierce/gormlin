package routing

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// AutoPoolID is the Auto choice's pool reference (seam.AutoPoolID).
	AutoPoolID = seam.AutoPoolID
	// AutoPoolName is Auto's pool name in receipts and the transcript route label.
	AutoPoolName = "Auto"

	// Where a member's level came from, for receipts: set by the operator on a
	// saved pool, or the project lead's declared tier map for Auto.
	LevelSourcePool      = "pool"
	LevelSourceAutoTiers = "auto:" + catalog.ModelTierSource

	// Auto's causes when it has no member to offer.
	AutoCauseRouteUnavailable = "auto_route_unavailable"
	AutoCauseNotListed        = "auto_models_not_listed"
	AutoCauseNoChatModels     = "auto_no_chat_models"
	AutoCauseNoTieredModels   = "auto_no_tiered_models"
	AutoCauseMapInvalid       = "auto_tier_map_invalid"

	// Why a listed chat model is not an Auto member.
	ExcludedUnavailable   = "marked_unavailable"
	ExcludedNoToolCalling = "tool_calling_unsupported"
	ExcludedNotInMap      = "not_in_tier_map"
	ExcludedSuperseded    = "superseded_by"
	ExcludedSameVersion   = "same_version_as"
	ExcludedVendorOrder   = "vendor_preference"
)

// AutoView is Auto for one account route: at most one current model per
// level from the project lead's tier map, all on that exact account, route, credential
// reference, payer and mode. When Auto cannot route, Cause and Unavailable
// say exactly why.
type AutoView struct {
	Pool              Pool            `json:"pool"`
	LevelSource       string          `json:"level_source"`
	Levels            []AutoLevel     `json:"levels"`
	VendorOrder       []string        `json:"vendor_order,omitempty"`
	VendorOrderSource string          `json:"vendor_order_source,omitempty"`
	Cause             string          `json:"cause,omitempty"`
	Unavailable       string          `json:"unavailable,omitempty"`
	Excluded          []AutoExclusion `json:"excluded,omitempty"`
	Decider           DeciderStatus   `json:"decider"`
}

// AutoLevel is one level on the route: the member that answers it, the
// current models that competed for it (more than one means the vendor
// preference picked), or, when the route has none, the nearest level's model
// that answers instead (the lower one on a tie).
type AutoLevel struct {
	Level      int      `json:"level"`
	Model      string   `json:"model,omitempty"`
	Vendor     string   `json:"vendor,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	AnsweredBy string   `json:"answered_by,omitempty"`
}

// AutoExclusion is a listed chat model Auto leaves out, and why.
type AutoExclusion struct {
	ModelID string `json:"model_id"`
	Reason  string `json:"reason"`
}

func emptyAuto(cause, message string) AutoView {
	return AutoView{Pool: Pool{ID: AutoPoolID, Name: AutoPoolName, OnFailure: OnFailureFail, Members: []Member{}},
		LevelSource: LevelSourceAutoTiers, Levels: []AutoLevel{}, Cause: cause, Unavailable: message}
}

// BuildAuto makes Auto's pool from the models one account route lists. route
// is the qualified account route (no model); every member copies it and sets
// only the model, so Auto can never change account or payer. routeVendor is
// the maker a direct route serves ("" for an aggregator); vendorOrder is the
// operator's vendor preference, most preferred first.
func BuildAuto(route seam.RouteModelIntent, observationID seam.OpaqueID, routeVendor string, models []seam.ProviderModel, vendorOrder []string) AutoView {
	view := emptyAuto("", "")
	if _, err := catalog.ModelTierRows(); err != nil {
		return emptyAuto(AutoCauseMapInvalid, "Auto's tier map could not be read: "+err.Error())
	}
	current, chat := currentModels(models, routeVendor, &view.Excluded)
	if chat == 0 {
		view.Cause, view.Unavailable = AutoCauseNoChatModels, "This account route lists no chat models, so Auto has nothing to choose from."
		return view
	}
	for level := 0; level < Levels; level++ {
		row := AutoLevel{Level: level}
		chosen, ok := pickByVendor(current[level], vendorOrder, &view.Excluded)
		if ok {
			row.Model, row.Vendor = chosen.id, chosen.vendor
			if len(current[level]) > 1 {
				for _, c := range current[level] {
					row.Candidates = append(row.Candidates, c.id)
				}
			}
			member := route
			member.PoolID, member.VendorModelID, member.ObservationID, member.ExplicitUnverified = "", chosen.id, observationID, false
			view.Pool.Members = append(view.Pool.Members, Member{Route: member, Effort: EffortAuto, Level: LevelPtr(level)})
		}
		view.Levels = append(view.Levels, row)
	}
	if len(view.Pool.Members) == 0 {
		view.Cause, view.Unavailable = AutoCauseNoTieredModels, fmt.Sprintf(
			"None of the %d chat models this account route lists is a current model of a family in Gormlin's tier map (%s), so Auto has nothing to choose from.",
			chat, catalog.ModelTierSource)
		return view
	}
	for i := range view.Levels {
		if view.Levels[i].Model == "" {
			if d, err := Pick(view.Pool, i, "", 0, nil); err == nil {
				view.Levels[i].AnsweredBy = view.Pool.Members[d.Chosen].Route.VendorModelID
			}
		}
	}
	return view
}

// MemberLevelSource names where member i's level came from, for the receipt.
func MemberLevelSource(pool Pool, i int) string {
	if pool.ID == AutoPoolID {
		return LevelSourceAutoTiers
	}
	return LevelSourcePool
}
