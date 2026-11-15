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
	// Vendor is the maker a direct route serves (DirectVendor), "" for an
	// aggregator whose model IDs name the maker.
	Vendor string
	// Listed is false when the route has no model list yet; Cause says why.
	Listed bool
	Cause  string
}

// AutoInventory qualifies an Auto choice's account route and reads its model
// list. An error means the route itself is unusable.
type AutoInventory interface {
	// AutoRoute reads the list the route last returned and never contacts a
	// provider; with none held yet, Listed is false and Cause says why.
	AutoRoute(ctx context.Context, choice seam.RouteModelIntent) (AutoRoute, error)
	// ListRoute is AutoRoute, joining or starting the route's listing when no
	// list is held. Only a send waits for it.
	ListRoute(ctx context.Context, choice seam.RouteModelIntent) (AutoRoute, error)
}

const maxReportedExclusions = 4096

// AutoSource builds Auto for the Chat menu and for each send from the same
// inventory read and the operator's vendor preference, and reports each
// left-out model and each vendor pick once.
type AutoSource struct {
	reportOwner *AutoSource
	inventory   AutoInventory
	vendorOrder func(context.Context) VendorOrder
	log         *slog.Logger
	mu          sync.Mutex
	reported    map[string]struct{}
}

// NewAutoSource reads routes from inventory; vendorOrder is the effective
// vendor preference (nil means the default with no direct accounts).
func NewAutoSource(inventory AutoInventory, vendorOrder func(context.Context) VendorOrder, log *slog.Logger) *AutoSource {
	if log == nil {
		log = slog.Default()
	}
	if vendorOrder == nil {
		vendorOrder = func(context.Context) VendorOrder { return EffectiveVendorOrder(nil, nil) }
	}
	return &AutoSource{inventory: inventory, vendorOrder: vendorOrder, log: log.With(seam.LogKeyModule, string(seam.ModuleRouting)),
		reported: map[string]struct{}{}}
}

// Read returns Auto's members for the choice's account route from the list
// the host holds, or an empty Auto whose Cause and Unavailable say exactly why
// it cannot route. A page read uses it: the menu reads Auto again when the
// route's listing lands (frontend useComposerModelPicker).
func (s *AutoSource) Read(ctx context.Context, choice seam.RouteModelIntent) AutoView {
	if s == nil || s.inventory == nil {
		return s.read(ctx, choice, nil)
	}
	return s.read(ctx, choice, s.inventory.AutoRoute)
}

// ReadListed is Read for a send: with no list held it waits for the route's
// listing.
func (s *AutoSource) ReadListed(ctx context.Context, choice seam.RouteModelIntent) AutoView {
	if s == nil || s.inventory == nil {
		return s.read(ctx, choice, nil)
	}
	return s.read(ctx, choice, s.inventory.ListRoute)
}

func (s *AutoSource) read(ctx context.Context, choice seam.RouteModelIntent,
	routeOf func(context.Context, seam.RouteModelIntent) (AutoRoute, error)) AutoView {
	if routeOf == nil {
		return emptyAuto(AutoCauseRouteUnavailable, "Auto is unavailable: this session has no provider model inventory.")
	}
	if !choice.IsAutoPool() || !choice.SelectionComplete() {
		return emptyAuto(AutoCauseRouteUnavailable, "Auto stays on one account: choose Auto on the account it should use.")
	}
	route, err := routeOf(ctx, choice)
	var view AutoView
	switch {
	case err != nil:
		view = emptyAuto(AutoCauseRouteUnavailable, inventoryErrorMessage(err))
		s.log.Warn("routing: Auto route unavailable", "receipt", true, "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID, "cause", inventoryDiagnostic(err))
	case !route.Listed:
		view = emptyAuto(AutoCauseNotListed, inventoryListingMessage(route.Cause))
	default:
		order := s.vendorOrder(ctx)
		view = BuildAuto(route.Route, route.ObservationID, route.Vendor, route.Models, order.Vendors)
		view.VendorOrder, view.VendorOrderSource = order.Vendors, order.Source
		s.report(choice, view)
	}
	s.log.Debug("routing: auto view", "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"execution_mode", choice.ExecutionMode, "observation_id", route.ObservationID, "route_vendor", route.Vendor,
		"members", memberLevels(view.Pool), "levels", levelText(view.Levels), "excluded", len(view.Excluded),
		"vendor_order", strings.Join(view.VendorOrder, ","), "vendor_order_source", view.VendorOrderSource,
		"cause", view.Cause, "inventory_cause", route.Cause, "level_source", LevelSourceAutoTiers)
	return view
}

// report writes one INFO receipt per left-out model and route, and one per
// vendor pick, once per process (the set is bounded; a full set starts over).
func (s *AutoSource) report(choice seam.RouteModelIntent, view AutoView) {
	if s.reportOwner != nil {
		s.reportOwner.report(choice, view)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	once := func(key string) bool {
		key = string(choice.RouteInstanceID) + "\x00" + key
		if _, done := s.reported[key]; done {
			return false
		}
		if len(s.reported) >= maxReportedExclusions {
			s.reported = map[string]struct{}{}
		}
		s.reported[key] = struct{}{}
		return true
	}
	for _, item := range view.Excluded {
		if once(item.ModelID + "\x00" + item.Reason) {
			s.log.Info("routing: auto leaves out model", "receipt", true, "decision_point", "auto_members",
				"vendor_model_id", item.ModelID, "reason", item.Reason, "account_id", choice.AccountID,
				"route_instance_id", choice.RouteInstanceID, "level_source", LevelSourceAutoTiers)
		}
	}
	for _, level := range view.Levels {
		if len(level.Candidates) > 1 && once(fmt.Sprintf("pick\x00%d\x00%s\x00%s", level.Level, level.Model, strings.Join(view.VendorOrder, ","))) {
			s.log.Info("routing: auto level pick", "receipt", true, "decision_point", "auto_members", "level", level.Level,
				"vendor_model_id", level.Model, "vendor", level.Vendor, "candidates", strings.Join(level.Candidates, ","),
				"vendor_order", strings.Join(view.VendorOrder, ","), "vendor_order_source", view.VendorOrderSource,
				"account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID)
		}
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

// levelText is "0=model,1=->nearest" per level, for logs.
func levelText(levels []AutoLevel) string {
	parts := make([]string, 0, len(levels))
	for _, l := range levels {
		model := l.Model
		if model == "" {
			model = "->" + l.AnsweredBy
		}
		parts = append(parts, fmt.Sprintf("%d=%s", l.Level, model))
	}
	return strings.Join(parts, ",")
}

// Capture changes operation inputs, not the lifetime of bounded log deduplication.
func (s *AutoSource) Capture(inventory AutoInventory, order VendorOrder) *AutoSource {
	return &AutoSource{inventory: inventory, vendorOrder: func(context.Context) VendorOrder { return order }, log: s.log, reportOwner: s}
}
