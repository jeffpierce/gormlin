package contextbudget

import (
	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DefaultWindowTokens is Gormlin's conservative window for a model whose
// limit is reported by neither the provider nor its documentation, and that
// the operator has not configured. It is the earlier implementation's default
// session window and message's unobserved preparation budget. Compacting
// earlier than a large model needs is acceptable; never compacting is not.
const DefaultWindowTokens int64 = 200_000

// WindowInput is everything the one resolution order may consult. Provider
// is a positive limit the provider itself reported (route inventory or a
// native turn), named by ProviderSource; MissingReason says why it is absent.
// FullInputWindow is the resolved choice (the conversation's, else the
// account's) to use the full window past a price line (seam.ApplyWindowPolicy).
type WindowInput struct {
	RouteTypeID     string
	VendorModelID   string
	Provider        int64
	ProviderSource  string
	MissingReason   string
	Configured      *int64
	FullInputWindow bool
}

// Window is a resolved raw input window. It is always positive. Derived marks
// a vendor_documented window computed from the documented context window
// minus max output, because the page states no maximum input.
//
// PriceTier is set when the model's own limit (ModelLimit) passes a
// documented long-context price tier: Capped names why Tokens is the tier,
// and OptIn says the account chose the full limit (window_price_tier.go).
type Window struct {
	Tokens          int64
	Source          string
	Reason          string
	Vendor          string
	DocURL          string
	Derived         bool
	ModelLimit      int64
	PriceTier       int64
	PriceTierDocURL string
	Capped          string
	OptIn           bool
}

type documentedTable struct {
	vendor string
	lookup func(string) (documentedlimits.Limit, bool)
}

// Only routes that talk to the vendor's own API use its documentation.
var documentedTables = map[string]documentedTable{
	providerconfig.RouteTypeOpenAIAPIHTTP: {documentedlimits.Vendor, documentedlimits.InputTokenLimit},
}

// ResolveWindow is the single budget-resolution order shared by the meter,
// the harness keyframe and proactive compaction:
//  1. the exact per-request/native runtime window;
//  2. the route inventory limit, reduced by a smaller operator window;
//  3. the vendor-documented limit for the exact model on that vendor's route;
//  4. the operator's configured window when no model limit is available;
//  5. DefaultWindowTokens.
//
// A model fact from 3 or 4 is capped at the model's documented long-context
// price tier unless the account opted into the full window.
func ResolveWindow(in WindowInput) Window {
	if in.Provider > 0 && in.ProviderSource == seam.ContextWindowSourcePlannedRequest {
		// This is a request planning bound, not a provider-stated model limit.
		return Window{Tokens: LimitWindow(in.Provider, in.Configured), Source: in.ProviderSource, Reason: in.MissingReason}
	}
	if in.Provider > 0 && in.ProviderSource == seam.ContextWindowSourceNativeProvider {
		return Window{Tokens: in.Provider, Source: in.ProviderSource}.withPriceTier(in)
	}
	reason := in.MissingReason
	if reason == "" {
		reason = "model_input_limit_unavailable"
	}
	providerLimit := int64(0)
	if in.Provider > 0 && in.ProviderSource == seam.ContextWindowSourceRouteInventory {
		providerLimit = in.Provider
	}
	if providerLimit > 0 {
		modelWindow := Window{Tokens: providerLimit, Source: seam.ContextWindowSourceRouteInventory}.withPriceTier(in)
		if in.Configured != nil && *in.Configured > 0 && *in.Configured <= providerLimit {
			// Keep the underlying price line even while a smaller operator bound
			// is selected. Removing that bound must restore the model policy,
			// not silently use its uncapped trained limit.
			modelWindow.Tokens, modelWindow.Source = *in.Configured, seam.ContextWindowSourceConfigured
			modelWindow.Reason, modelWindow.ModelLimit = "operator_configured_override", providerLimit
			modelWindow.Capped, modelWindow.OptIn = "", false
			return modelWindow
		}
		return modelWindow
	}
	if table, ok := documentedTables[in.RouteTypeID]; ok && in.VendorModelID != "" {
		if limit, found := table.lookup(in.VendorModelID); found && limit.InputTokens > 0 {
			return Window{Tokens: limit.InputTokens, Source: seam.ContextWindowSourceVendorDocumented,
				Reason: reason, Vendor: table.vendor, DocURL: limit.DocURL, Derived: limit.Derived}.withPriceTier(in)
		}
	}
	if in.Configured != nil && *in.Configured > 0 {
		return Window{Tokens: *in.Configured, Source: seam.ContextWindowSourceConfigured,
			Reason: reason}
	}
	return Window{Tokens: DefaultWindowTokens, Source: seam.ContextWindowSourceGormlinDefault, Reason: reason}
}

// ProviderReported reports whether a window source is a model fact rather
// than an operator setting or Gormlin's default. Settings-derived windows are
// re-resolved whenever the settings in force change.
func ProviderReported(source string) bool {
	switch source {
	case seam.ContextWindowSourceRouteInventory, seam.ContextWindowSourceNativeProvider,
		seam.ContextWindowSourceVendorDocumented:
		return true
	}
	return false
}

// Apply stamps a resolved window onto a measurement.
func (w Window) Apply(m *seam.ContextWindowMeasurement) {
	tokens := w.Tokens
	m.WindowTokens = &tokens
	m.WindowSource, m.WindowSourceReason, m.WindowSourceVendor = w.Source, w.Reason, w.Vendor
	m.WindowSourceDerived = w.Derived
	m.WindowCapped, m.WindowLongContextOptIn = w.Capped, w.OptIn
	m.WindowModelLimitTokens, m.WindowPriceTierTokens = nil, nil
	if w.ModelLimit > 0 {
		limit := w.ModelLimit
		m.WindowModelLimitTokens = &limit
	}
	if w.PriceTier > 0 {
		tier := w.PriceTier
		m.WindowPriceTierTokens = &tier
	}
}
