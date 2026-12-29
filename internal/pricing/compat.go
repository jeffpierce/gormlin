package pricing

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PublishCompatRates records one account's stated rates as a snapshot keyed by
// the account's own pricing identity. An empty successful publication replaces
// current prices with an empty snapshot; old snapshots remain historical evidence.
// A rate for seam.CompatEveryModel prices every model of the account.
func (s *Store) PublishCompatRates(accountID, source string, rates []seam.CompatModelRate) {
	if accountID == "" {
		return
	}
	vendor := seam.PricingVendorForCompatAccount(accountID)
	s.compatMu.Lock()
	delete(s.compatSources, vendor)
	s.compatMu.Unlock()
	sorted := append([]seam.CompatModelRate(nil), rates...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Model < sorted[j].Model })
	rows := make([]seam.PricingRate, 0, len(sorted)*3)
	digest := sha256.New()
	encoded := json.NewEncoder(digest)
	for _, r := range sorted {
		_ = encoded.Encode(r)
		rows = append(rows, compatRateRows(seam.PricingRate{VendorID: vendor, VendorModelID: r.Model, ModelDisplayName: r.Model,
			ServiceTier: "standard", Currency: "USD", SourceLocator: "account:" + accountID, RateSource: source}, r.Price)...)
	}
	now := time.Now().UTC()
	snapshot := seam.PricingSnapshot{SnapshotID: seam.NewOpaqueID(), VendorID: vendor, SourceURL: "account:" + accountID + ":" + source,
		ContentSHA256: hex.EncodeToString(digest.Sum(nil)), ObservedAt: now, ParserVersion: "compat_account_v1",
		CalculationVersion: seam.PricingCalculationV1, Currency: "USD", Rates: rows}
	status := seam.PricingStatus{ObservationID: seam.NewOpaqueID(), VendorID: vendor, SourceURL: snapshot.SourceURL, State: "available",
		LastObservedAt: &now, LastSuccessAt: &now, ContentSHA256: snapshot.ContentSHA256, ParserVersion: snapshot.ParserVersion,
		SnapshotID: snapshot.SnapshotID}
	s.mem.addSnapshot(snapshot, status)
	effect := "current_account_prices_replaced"
	if len(rows) == 0 {
		effect = "current_account_prices_withdrawn"
	}
	s.log.Info("pricing: account rates published", "module", "pricing", "vendor", vendor, "source", source,
		"models", len(sorted), "snapshot_id", snapshot.SnapshotID, "effect", effect)
}

// compatRateRows are one model's rows: each price it states, and an
// unavailable row for one that cannot be worked out, so that cost is said to
// be missing. With prices for long requests each tier's rows are banded by the
// request's input tokens. A price not stated has no row.
func compatRateRows(row seam.PricingRate, price seam.ModelListedPrice) []seam.PricingRate {
	tiers := append([]seam.ModelListedPrice{price}, price.Long...)
	var rows []seam.PricingRate
	for i, tier := range tiers {
		if len(tiers) > 1 {
			row.ContextBand, row.ContextMinInclusive, row.ContextMaxExclusive = bandShort, nil, nil
			if i > 0 {
				row.ContextBand, row.ContextMinInclusive = bandLong, intPtr(tier.AboveInputTokens+1)
			}
			if i+1 < len(tiers) {
				row.ContextMaxExclusive = intPtr(tiers[i+1].AboveInputTokens + 1)
			}
		}
		for _, stated := range []struct{ category, price string }{{"input", tier.InputPerMillion}, {"output", tier.OutputPerMillion},
			{"cache_read", tier.CachedInputPerMillion}, {"cache_write", tier.CacheWritePerMillion}, {compatReasoning, ""}, {compatRequestFee, ""}, {compatImage, ""}} {
			reason := tier.NotApplied[stated.category]
			if stated.price == "" && reason == "" {
				continue
			}
			row.Category, row.UnpricedReason, row.Available, row.PricePerMillion = stated.category, reason, reason == "", nil
			if row.Available {
				row.PricePerMillion = stringPtr(stated.price)
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// Categories of a host's list that only say a cost is missing: a price of its
// own for reasoning tokens, a price per request, and a higher price for pictures.
const (
	compatReasoning  = "reasoning"
	compatRequestFee = "request"
	compatImage      = "image"
)

func compatVendor(vendorID string) bool {
	return strings.HasPrefix(vendorID, seam.PricingSourceOpenAICompat+":")
}

// compatStates says whether the account states a price for category in the
// request's band, worked out or not.
func compatStates(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot, category string, band requestBand) bool {
	_, reason := selectRate(request, snapshot, category, band)
	return band.name != bandInputUnobserved && reason != reasonNoRate
}

// compatOneInputPrice says whether cached input costs what other input costs:
// then the input's cost is known however much of it came from the cache.
func compatOneInputPrice(request seam.PricingEstimateRequest, snapshot *seam.PricingSnapshot, band requestBand) bool {
	input, _ := selectRate(request, snapshot, "input", band)
	cached, _ := selectRate(request, snapshot, "cache_read", band)
	if input == nil || cached == nil {
		return false
	}
	a, okA := new(big.Rat).SetString(*input.PricePerMillion)
	b, okB := new(big.Rat).SetString(*cached.PricePerMillion)
	return okA && okB && a.Cmp(b) == 0
}

// PublishCompatSource records that a published source prices the account:
// its estimates and quotes are made from that source's latest snapshot, under
// that source's identity. vendor must be a published source this store
// fetches; anything else withdraws the account's prices.
func (s *Store) PublishCompatSource(accountID, vendor string) {
	if accountID == "" {
		return
	}
	key := seam.PricingVendorForCompatAccount(accountID)
	if _, ok := s.source(vendor); !ok {
		s.PublishCompatRates(accountID, "unpriced", nil)
		s.log.Warn("pricing: account price source is not a published source", "module", "pricing", "vendor", key,
			"source_vendor", vendor, "effect", "current_account_prices_withdrawn")
		return
	}
	s.compatMu.Lock()
	s.compatSources[key] = vendor
	s.compatMu.Unlock()
	s.log.Info("pricing: account priced by published source", "module", "pricing", "vendor", key, "source_vendor", vendor,
		"effect", "account_requests_valued_from_published_snapshot")
}

// CompatSource is the published source that prices an OpenAI-compatible
// account's pricing identity, if one does.
func (s *Store) CompatSource(vendorID string) (string, bool) {
	s.compatMu.Lock()
	defer s.compatMu.Unlock()
	source, ok := s.compatSources[vendorID]
	return source, ok
}

// resolveVendor names the snapshot vendor a request is priced from: the
// published source bound to a compatible account, otherwise the request's own.
func (s *Store) resolveVendor(request seam.PricingEstimateRequest) seam.PricingEstimateRequest {
	if source, ok := s.CompatSource(request.VendorID); ok {
		request.VendorID = source
	}
	return request
}

// compatEveryModelRate says whether rate is an OpenAI-compatible account's
// typed price (Model seam.CompatEveryModel) for the account and tier the
// request names: that one rate prices every model of the account.
func compatEveryModelRate(rate *seam.PricingRate, request seam.PricingEstimateRequest) bool {
	return rate.VendorModelID == seam.CompatEveryModel && rate.VendorID == request.VendorID && request.VendorModelID != "" &&
		compatVendor(request.VendorID) && rate.ServiceTier == request.ServiceTier
}

// compatModelRowExists says whether the snapshot holds a typed price of the
// requested model's own. It prices the model alone: a price it leaves out
// (cached input) is not taken from the account-wide row (seam.CompatEveryModel).
func compatModelRowExists(snapshot *seam.PricingSnapshot, request seam.PricingEstimateRequest) bool {
	for i := range snapshot.Rates {
		rate := &snapshot.Rates[i]
		if rate.VendorID == request.VendorID && rate.VendorModelID == request.VendorModelID &&
			rate.ServiceTier == request.ServiceTier {
			return true
		}
	}
	return false
}

var _ seam.CompatRatePublisher = (*Store)(nil)
