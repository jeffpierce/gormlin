package routing

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AutoRoute is one account route as Auto reads it.
type AutoRoute struct {
	// Route is the choice's account route qualified against the current
	// configuration: account, route, credential reference, payer and mode, no model.
	Route         seam.RouteModelIntent
	ObservationID seam.OpaqueID
	Models        []seam.ProviderModel
	// Listed is false when the route has no model list yet; Cause says why.
	Listed bool
	Cause  string
}

// AutoInventory qualifies an Auto choice's account route and reads the model
// list the route last returned. An error means the route itself is unusable.
type AutoInventory interface {
	AutoRoute(ctx context.Context, choice seam.RouteModelIntent) (AutoRoute, error)
}

const maxReportedExclusions = 4096

// AutoSource builds Auto for the Chat menu and for each send from the same
// inventory read, and reports each left-out model once.
type AutoSource struct {
	inventory AutoInventory
	log       *slog.Logger
	mu        sync.Mutex
	reported  map[string]struct{}
}

func NewAutoSource(inventory AutoInventory, log *slog.Logger) *AutoSource {
	if log == nil {
		log = slog.Default()
	}
	return &AutoSource{inventory: inventory, log: log.With(seam.LogKeyModule, string(seam.ModuleRouting)), reported: map[string]struct{}{}}
}

// Read returns Auto for the choice's account route, or an empty Auto whose
// Cause and Unavailable say exactly why it cannot route.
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
		view = BuildAuto(route.Route, route.ObservationID, route.Models)
		s.reportExclusions(choice, view.Excluded)
	}
	s.log.Debug("routing: auto view", "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"execution_mode", choice.ExecutionMode, "observation_id", route.ObservationID, "members", memberTiers(view.Pool),
		"excluded", len(view.Excluded), "cause", view.Cause, "tier_source", view.TierSource)
	return view
}

// reportExclusions writes one INFO receipt per left-out model and route, once
// per process (the set is bounded; a full set starts over).
func (s *AutoSource) reportExclusions(choice seam.RouteModelIntent, excluded []AutoExclusion) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range excluded {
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
			"route_instance_id", choice.RouteInstanceID, "tier_source", catalog.ModelTierSource)
	}
}

// memberTiers is "tier=model(tier source)" per member, for logs and receipts.
func memberTiers(pool Pool) string {
	parts := make([]string, 0, len(pool.Members))
	for i, member := range pool.Members {
		parts = append(parts, fmt.Sprintf("%s=%s(%s)", member.EffectiveTier(), member.Route.VendorModelID, MemberTierSource(pool, i)))
	}
	return strings.Join(parts, ",")
}
