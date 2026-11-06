package routing

import (
	"fmt"
	"math/big"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// AutoPoolID is the Auto choice's pool reference (seam.AutoPoolID).
	AutoPoolID = seam.AutoPoolID
	// AutoPoolName is Auto's pool name in receipts and the transcript route label.
	AutoPoolName = "Auto"

	// Where a member's role came from, for receipts: set on a saved pool
	// member, the efficient default of an untagged one, or Auto's prices.
	RoleSourcePool        = "pool"
	RoleSourcePoolDefault = "pool_untagged_efficient"
	RoleSourceAutoPrice   = "auto:published_price"

	// PriceBasis is the one formula Auto ranks by: the vendor's published
	// standard-tier price in the shortest context band, input per million
	// tokens plus output per million tokens, in USD (internal/pricing).
	PriceBasis = "standard service tier, shortest context band: input + output USD per million tokens"

	// Auto's causes when it has no member to offer.
	AutoCauseRouteUnavailable = "auto_route_unavailable"
	AutoCauseNotListed        = "auto_models_not_listed"
	AutoCauseNoChatModels     = "auto_no_chat_models"
	AutoCauseNoPricedModels   = "auto_no_priced_models"

	// Why a listed chat model is not an Auto candidate.
	ExcludedUnavailable   = "marked_unavailable"
	ExcludedNoToolCalling = "tool_calling_unsupported"
	ExcludedNoPrice       = "no_published_price"
)

// ModelPrice is one model's published price per PriceBasis; Reason says why
// there is none. SnapshotID is the pricing snapshot it was read from.
type ModelPrice struct {
	InputPerMillion  string
	OutputPerMillion string
	SnapshotID       string
	Reason           string
}

// AutoView is Auto for one account route: the lowest-priced chat model as the
// efficient member and the highest-priced as the capable one, all on that
// exact account, route, credential reference, payer and mode. When Auto
// cannot route, Cause and Unavailable say exactly why (Pool may still list
// the members it would use, for example while the decision model is missing).
type AutoView struct {
	Pool          Pool              `json:"pool"`
	RoleSource    string            `json:"role_source"`
	PriceBasis    string            `json:"price_basis"`
	PricingVendor string            `json:"pricing_vendor,omitempty"`
	Prices        []AutoMemberPrice `json:"prices,omitempty"`
	Cause         string            `json:"cause,omitempty"`
	Unavailable   string            `json:"unavailable,omitempty"`
	Excluded      []AutoExclusion   `json:"excluded,omitempty"`
	Decider       DeciderStatus     `json:"decider"`
}

// AutoMemberPrice is the published price that put a model in its role.
type AutoMemberPrice struct {
	ModelID          string   `json:"model_id"`
	Role             PoolRole `json:"role"`
	InputPerMillion  string   `json:"input_per_million"`
	OutputPerMillion string   `json:"output_per_million"`
	SnapshotID       string   `json:"snapshot_id,omitempty"`
}

// AutoExclusion is a listed chat model Auto leaves out, and why.
type AutoExclusion struct {
	ModelID string `json:"model_id"`
	Reason  string `json:"reason"`
}

func emptyAuto(cause, message string) AutoView {
	return AutoView{Pool: Pool{ID: AutoPoolID, Name: AutoPoolName, OnFailure: OnFailureFail, Members: []Member{}},
		RoleSource: RoleSourceAutoPrice, PriceBasis: PriceBasis, Cause: cause, Unavailable: message}
}

type pricedModel struct {
	id    string
	price ModelPrice
	total *big.Rat
}

// BuildAuto makes Auto's pool from the models one account route lists. route
// is the qualified account route (no model); every member copies it and sets
// only the model, so Auto can never change account or payer. Candidates are
// the listed chat models that are not marked unavailable, not reported unable
// to call tools, and have a published price; ties keep the listing order.
func BuildAuto(route seam.RouteModelIntent, observationID seam.OpaqueID, models []seam.ProviderModel, priceOf func(modelID string) ModelPrice) AutoView {
	view := emptyAuto("", "")
	var priced []pricedModel
	chat, firstReason := 0, ""
	for _, model := range models {
		if model.ChatUnsupported() {
			continue
		}
		chat++
		switch {
		case model.UnavailableReason != "":
			view.Excluded = append(view.Excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedUnavailable + ": " + model.UnavailableReason})
			continue
		case model.Capabilities != nil && model.Capabilities.ToolCalling != nil && !*model.Capabilities.ToolCalling:
			view.Excluded = append(view.Excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedNoToolCalling})
			continue
		}
		price := priceOf(model.ID)
		total, ok := priceTotal(price)
		if !ok {
			reason := price.Reason
			if reason == "" {
				reason = "price_unparseable"
			}
			if firstReason == "" {
				firstReason = reason
			}
			view.Excluded = append(view.Excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedNoPrice + ": " + reason})
			continue
		}
		priced = append(priced, pricedModel{id: model.ID, price: price, total: total})
	}
	switch {
	case chat == 0:
		view.Cause, view.Unavailable = AutoCauseNoChatModels, "This account route lists no chat models, so Auto has nothing to choose from."
		return view
	case len(priced) == 0:
		view.Cause, view.Unavailable = AutoCauseNoPricedModels, fmt.Sprintf(
			"None of the %d chat models this account route lists has a published price Gormlin has read (%s), so Auto cannot rank them. Auto is off; it never falls back to a fixed table.",
			chat, firstReason)
		return view
	}
	low, high := priced[0], priced[0]
	for _, item := range priced[1:] {
		if item.total.Cmp(low.total) < 0 {
			low = item
		}
		if item.total.Cmp(high.total) > 0 {
			high = item
		}
	}
	add := func(item pricedModel, role PoolRole) {
		member := route
		member.PoolID, member.VendorModelID, member.ObservationID, member.ExplicitUnverified = "", item.id, observationID, false
		view.Pool.Members = append(view.Pool.Members, Member{Route: member, Effort: EffortAuto, Role: role})
		view.Prices = append(view.Prices, AutoMemberPrice{ModelID: item.id, Role: role, InputPerMillion: item.price.InputPerMillion,
			OutputPerMillion: item.price.OutputPerMillion, SnapshotID: item.price.SnapshotID})
	}
	add(low, RoleEfficient)
	if high.id != low.id {
		add(high, RoleCapable)
	}
	return view
}

// priceTotal is input + output per million; false when either is missing.
func priceTotal(price ModelPrice) (*big.Rat, bool) {
	if price.Reason != "" || price.InputPerMillion == "" || price.OutputPerMillion == "" {
		return nil, false
	}
	in, okIn := new(big.Rat).SetString(price.InputPerMillion)
	out, okOut := new(big.Rat).SetString(price.OutputPerMillion)
	if !okIn || !okOut || in.Sign() < 0 || out.Sign() < 0 {
		return nil, false
	}
	return in.Add(in, out), true
}

// MemberRoleSource names where member i's role came from, for the receipt.
func MemberRoleSource(pool Pool, i int) string {
	switch {
	case pool.ID == AutoPoolID:
		return RoleSourceAutoPrice
	case pool.Members[i].Role == "":
		return RoleSourcePoolDefault
	default:
		return RoleSourcePool
	}
}
