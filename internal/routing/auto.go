package routing

import (
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// AutoPoolID is the Auto choice's pool reference (seam.AutoPoolID).
	AutoPoolID = seam.AutoPoolID
	// AutoPoolName is Auto's pool name in receipts and the transcript route label.
	AutoPoolName = "Auto"

	// Where a member's level came from, for receipts: set by the operator on a
	// saved pool, or Auto's price order.
	LevelSourcePool      = "pool"
	LevelSourceAutoPrice = "auto:published_price"

	// PriceBasis is the one formula Auto groups and orders by: the vendor's
	// published standard-tier price in the shortest context band, input per
	// million tokens plus output per million tokens, in USD (internal/pricing).
	PriceBasis = "standard service tier, shortest context band: input + output USD per million tokens"

	// Auto's causes when it has no member to offer.
	AutoCauseRouteUnavailable = "auto_route_unavailable"
	AutoCauseNotListed        = "auto_models_not_listed"
	AutoCauseNoChatModels     = "auto_no_chat_models"
	AutoCauseNoPricedModels   = "auto_no_priced_models"
	AutoCauseGroupAmbiguous   = "auto_price_group_ambiguous"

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

// AutoView is Auto for one account route: one member per price group the
// four levels map to, cheapest first, all on that exact account, route,
// credential reference, payer and mode. When Auto cannot route, Cause and
// Unavailable say exactly why (Pool may still list the members it would
// use, for example while the decision model is missing).
type AutoView struct {
	Pool          Pool             `json:"pool"`
	LevelSource   string           `json:"level_source"`
	PriceBasis    string           `json:"price_basis"`
	PricingVendor string           `json:"pricing_vendor,omitempty"`
	Groups        []AutoPriceGroup `json:"groups,omitempty"`
	Cause         string           `json:"cause,omitempty"`
	Unavailable   string           `json:"unavailable,omitempty"`
	Excluded      []AutoExclusion  `json:"excluded,omitempty"`
	Decider       DeciderStatus    `json:"decider"`
}

// AutoPriceGroup is one distinct price point on the route (PriceBasis),
// cheapest first: every candidate at that price in listing order, the newest
// of them by the listing's release date, and the decided levels it answers.
type AutoPriceGroup struct {
	PricePerMillion string   `json:"price_per_million"`
	Models          []string `json:"models"`
	Chosen          string   `json:"chosen,omitempty"`
	Levels          []int    `json:"levels,omitempty"`
	// Ambiguous says why no single newest model could be named.
	Ambiguous string `json:"ambiguous,omitempty"`
}

// AutoExclusion is a listed chat model Auto leaves out, and why.
type AutoExclusion struct {
	ModelID string `json:"model_id"`
	Reason  string `json:"reason"`
}

func emptyAuto(cause, message string) AutoView {
	return AutoView{Pool: Pool{ID: AutoPoolID, Name: AutoPoolName, OnFailure: OnFailureFail, Members: []Member{}},
		LevelSource: LevelSourceAutoPrice, PriceBasis: PriceBasis, Cause: cause, Unavailable: message}
}

// BuildAuto makes Auto's pool from the models one account route lists. route
// is the qualified account route (no model); every member copies it and sets
// only the model, so Auto can never change account or payer. Candidates are
// the listed chat models that are not marked unavailable, not reported unable
// to call tools, and have a published price. They are grouped by distinct
// price, groups ordered cheapest first; with k groups, level i answers with
// group round(i*(k-1)/3), whose newest model is the member.
func BuildAuto(route seam.RouteModelIntent, observationID seam.OpaqueID, models []seam.ProviderModel, priceOf func(modelID string) ModelPrice) AutoView {
	view := emptyAuto("", "")
	groups, chat, firstReason := priceGroups(models, priceOf, &view.Excluded)
	switch {
	case chat == 0:
		view.Cause, view.Unavailable = AutoCauseNoChatModels, "This account route lists no chat models, so Auto has nothing to choose from."
		return view
	case len(groups) == 0:
		view.Cause, view.Unavailable = AutoCauseNoPricedModels, fmt.Sprintf(
			"None of the %d chat models this account route lists has a published price Gormlin has read (%s), so Auto cannot rank them. Auto is off; it never falls back to a fixed table.",
			chat, firstReason)
		return view
	}
	k := len(groups)
	memberOf := map[int]int{} // group index -> member index
	for level := 0; level < Levels; level++ {
		g := int(math.Round(float64(level*(k-1)) / 3))
		group := &groups[g]
		group.view.Levels = append(group.view.Levels, level)
		if _, done := memberOf[g]; done {
			continue
		}
		if group.view.Ambiguous != "" && view.Cause == "" {
			view.Cause, view.Unavailable = AutoCauseGroupAmbiguous, fmt.Sprintf(
				"Auto cannot pick the level-%d model: %s. Auto is off; it never falls back to a fixed table.", level, group.view.Ambiguous)
		}
		member := route
		member.PoolID, member.VendorModelID, member.ObservationID, member.ExplicitUnverified = "", group.view.Chosen, observationID, false
		memberOf[g] = len(view.Pool.Members)
		view.Pool.Members = append(view.Pool.Members, Member{Route: member, Effort: EffortAuto, Level: LevelPtr(level)})
	}
	for _, group := range groups {
		view.Groups = append(view.Groups, group.view)
	}
	if view.Cause != "" {
		view.Pool.Members = []Member{}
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

// ratText is a price as a short decimal ("0.6", "60").
func ratText(r *big.Rat) string {
	text := strings.TrimRight(r.FloatString(6), "0")
	return strings.TrimSuffix(text, ".")
}

// MemberLevelSource names where member i's level came from, for the receipt.
func MemberLevelSource(pool Pool, i int) string {
	if pool.ID == AutoPoolID {
		return LevelSourceAutoPrice
	}
	return LevelSourcePool
}
