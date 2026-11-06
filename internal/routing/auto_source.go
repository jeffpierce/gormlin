package routing

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AutoRoute is one account route as Auto reads it.
type AutoRoute struct {
	// Route is the choice's account route qualified against the current
	// configuration: account, route, credential reference, payer and mode, no model.
	Route         seam.RouteModelIntent
	ObservationID seam.OpaqueID
	Models        []seam.ProviderModel
	// PricingVendor is the pricing source for this route's vendor ("" when
	// Gormlin reads no published prices for it).
	PricingVendor string
	// Listed is false when the route has no model list yet; Cause says why.
	Listed bool
	Cause  string
}

// AutoInventory qualifies an Auto choice's account route and reads the model
// list the route last returned. An error means the route itself is unusable.
type AutoInventory interface {
	AutoRoute(ctx context.Context, choice seam.RouteModelIntent) (AutoRoute, error)
}

// PriceReader reads one model's published price per PriceBasis from
// internal/pricing, the one authoritative copy.
type PriceReader interface {
	ModelPrice(ctx context.Context, pricingVendor, modelID string) ModelPrice
}

const maxReportedExclusions = 4096

// AutoSource builds Auto for the Chat menu and for each send from the same
// inventory and price reads, and reports each left-out model once.
type AutoSource struct {
	inventory AutoInventory
	prices    PriceReader
	log       *slog.Logger
	mu        sync.Mutex
	reported  map[string]struct{}
}

func NewAutoSource(inventory AutoInventory, prices PriceReader, log *slog.Logger) *AutoSource {
	if log == nil {
		log = slog.Default()
	}
	return &AutoSource{inventory: inventory, prices: prices, log: log.With(seam.LogKeyModule, string(seam.ModuleRouting)), reported: map[string]struct{}{}}
}

// Read returns Auto's members for the choice's account route, or an empty
// Auto whose Cause and Unavailable say exactly why it cannot route.
func (s *AutoSource) Read(ctx context.Context, choice seam.RouteModelIntent) AutoView {
	if s == nil || s.inventory == nil {
		return emptyAuto(AutoCauseRouteUnavailable, "Auto is unavailable: this session has no provider model inventory.")
	}
	if !choice.IsAutoPool() || !choice.SelectionComplete() {
		return emptyAuto(AutoCauseRouteUnavailable, "Auto stays on one account: choose a model on the account Auto should use, then choose Auto.")
	}
	route, err := s.inventory.AutoRoute(ctx, choice)
	var view AutoView
	switch {
	case err != nil:
		view = emptyAuto(AutoCauseRouteUnavailable, fmt.Sprintf(
			"Auto's account route is no longer usable (%v). Choose a model on an available account, then choose Auto.", err))
	case !route.Listed:
		view = emptyAuto(AutoCauseNotListed, fmt.Sprintf(
			"Auto needs this account route's model list, which has not been read yet (%s).", route.Cause))
	default:
		view = BuildAuto(route.Route, route.ObservationID, route.Models, func(modelID string) ModelPrice {
			switch {
			case route.PricingVendor == "":
				return ModelPrice{Reason: "no_published_pricing_source_for_vendor"}
			case s.prices == nil:
				return ModelPrice{Reason: "pricing_unavailable"}
			}
			return s.prices.ModelPrice(ctx, route.PricingVendor, modelID)
		})
		view.PricingVendor = route.PricingVendor
		s.reportExclusions(choice, view.Excluded)
	}
	s.log.Debug("routing: auto view", "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"execution_mode", choice.ExecutionMode, "observation_id", route.ObservationID, "pricing_vendor", route.PricingVendor,
		"members", memberLevels(view.Pool), "price_groups", groupText(view.Groups), "excluded", len(view.Excluded),
		"cause", view.Cause, "price_basis", PriceBasis)
	return view
}

// noSnapshot is the exclusion every model gets before Gormlin has read the
// vendor's prices at all (just after start); the view's reason says it once.
const noSnapshot = ExcludedNoPrice + ": no_successful_pricing_snapshot"

// reportExclusions writes one INFO receipt per left-out model and route, once
// per process (the set is bounded; a full set starts over).
func (s *AutoSource) reportExclusions(choice seam.RouteModelIntent, excluded []AutoExclusion) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range excluded {
		if item.Reason == noSnapshot {
			continue
		}
		key := string(choice.RouteInstanceID) + "\x00" + item.ModelID + "\x00" + item.Reason
		if _, done := s.reported[key]; done {
			continue
		}
		if len(s.reported) >= maxReportedExclusions {
			s.reported = map[string]struct{}{}
		}
		s.reported[key] = struct{}{}
		s.log.Info("routing: auto leaves out model", "receipt", true, "decision_point", "auto_members",
			"vendor_model_id", item.ModelID, "reason", item.Reason, "account_id", choice.AccountID,
			"route_instance_id", choice.RouteInstanceID, "level_source", LevelSourceAutoPrice)
	}
}

// memberLevels is "level=model(level source)" per member, for logs and receipts.
func memberLevels(pool Pool) string {
	parts := make([]string, 0, len(pool.Members))
	for i, member := range pool.Members {
		parts = append(parts, fmt.Sprintf("%d=%s(%s)", member.LevelOf(), member.Route.VendorModelID, MemberLevelSource(pool, i)))
	}
	return strings.Join(parts, ",")
}

// groupText is "price:chosen[levels]{n}" per Auto price group, cheapest first, for logs.
func groupText(groups []AutoPriceGroup) string {
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		chosen := g.Chosen
		if g.Ambiguous != "" {
			chosen = "ambiguous"
		}
		parts = append(parts, fmt.Sprintf("%s:%s%v{%d}", g.PricePerMillion, chosen, g.Levels, len(g.Models)))
	}
	return strings.Join(parts, ",")
}
