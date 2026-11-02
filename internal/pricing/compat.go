package pricing

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PublishCompatRates records one account's stated rates as a snapshot keyed by
// the account's own pricing identity. An empty list publishes nothing: the
// account keeps reading as unpriced until a source states a rate. Nothing here
// guesses a price.
func (s *Store) PublishCompatRates(accountID, source string, rates []seam.CompatModelRate) {
	if accountID == "" || len(rates) == 0 {
		return
	}
	vendor := seam.PricingVendorForCompatAccount(accountID)
	sorted := append([]seam.CompatModelRate(nil), rates...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Model < sorted[j].Model })
	rows := make([]seam.PricingRate, 0, len(sorted)*2)
	var digest strings.Builder
	for _, r := range sorted {
		digest.WriteString(r.Model + "|" + r.InputPerMillion + "|" + r.OutputPerMillion + "\n")
		for _, cat := range []struct{ name, price string }{{"input", r.InputPerMillion}, {"output", r.OutputPerMillion}} {
			price := cat.price
			rows = append(rows, seam.PricingRate{VendorID: vendor, VendorModelID: r.Model, ModelDisplayName: r.Model,
				ServiceTier: "standard", Category: cat.name, Currency: "USD", PricePerMillion: &price, Available: true,
				SourceLocator: "account:" + accountID, RateSource: source})
		}
	}
	sum := sha256.Sum256([]byte(digest.String()))
	now := time.Now().UTC()
	snapshot := seam.PricingSnapshot{SnapshotID: seam.NewOpaqueID(), VendorID: vendor, SourceURL: "account:" + accountID + ":" + source,
		ContentSHA256: hex.EncodeToString(sum[:]), ObservedAt: now, ParserVersion: "compat_account_v1",
		CalculationVersion: seam.PricingCalculationV1, Currency: "USD", Rates: rows}
	status := seam.PricingStatus{ObservationID: seam.NewOpaqueID(), VendorID: vendor, SourceURL: snapshot.SourceURL, State: "available",
		LastObservedAt: &now, LastSuccessAt: &now, ContentSHA256: snapshot.ContentSHA256, ParserVersion: snapshot.ParserVersion,
		SnapshotID: snapshot.SnapshotID}
	s.mem.addSnapshot(snapshot, status)
	s.log.Info("pricing: account rates published", "module", "pricing", "vendor", vendor, "source", source,
		"models", len(sorted), "snapshot_id", snapshot.SnapshotID)
}

var _ seam.CompatRatePublisher = (*Store)(nil)
