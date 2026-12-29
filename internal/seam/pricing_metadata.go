package seam

import (
	"context"
	"errors"
	"time"
)

// ErrPricingMetadataCursor identifies a malformed, unsupported, or
// vendor-mismatched pricing-history cursor at the read boundary.
var ErrPricingMetadataCursor = errors.New("pricing snapshot metadata cursor is invalid")

type PricingSnapshotMetadataQuery struct {
	VendorID string `json:"vendor_id"`
	Limit    int    `json:"limit,omitempty"`
	Cursor   string `json:"cursor,omitempty"`
}

type PricingSnapshotMetadata struct {
	SnapshotID         OpaqueID      `json:"snapshot_id"`
	VendorID           string        `json:"vendor_id"`
	SourceURL          string        `json:"source_url"`
	ContentSHA256      string        `json:"content_sha256"`
	ObservedAt         time.Time     `json:"observed_at"`
	EffectiveDate      string        `json:"effective_date,omitempty"`
	ParserVersion      string        `json:"parser_version"`
	CalculationVersion string        `json:"calculation_version"`
	Currency           string        `json:"currency"`
	Rules              []PricingRule `json:"rules,omitempty"`
}

type PricingSnapshotMetadataPage struct {
	VendorID   string                    `json:"vendor_id"`
	Snapshots  []PricingSnapshotMetadata `json:"snapshots"`
	NextCursor string                    `json:"next_cursor,omitempty"`
}

// PricingSnapshotMetadataReader pages snapshot headers without loading rates.
// Full immutable rate rows are read only through PricingAuthority.Snapshot.
type PricingSnapshotMetadataReader interface {
	SnapshotMetadata(context.Context, PricingSnapshotMetadataQuery) (PricingSnapshotMetadataPage, error)
}
