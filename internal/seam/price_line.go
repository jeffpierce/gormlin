package seam

// PriceLine is the largest request input a vendor still bills at the lower
// standard rate for one exact model. SourceURL names the page it came from
// and Basis says whether snapshot rows or the documented tier supplied it.
type PriceLine struct {
	Tokens    int64
	SourceURL string
	Basis     string
}

const (
	PriceLineBasisSnapshot   = "pricing_snapshot"
	PriceLineBasisDocumented = "documented_tier"
)

// PriceLineSource answers PriceLine for a vendor's exact model. The pricing
// store implements it; the context budget reads it without seeing the store.
// SnapshotAvailable says whether the vendor's pricing has been read at all.
type PriceLineSource interface {
	PriceLine(vendorID, vendorModelID string) (PriceLine, bool)
	SnapshotAvailable(vendorID string) bool
}
