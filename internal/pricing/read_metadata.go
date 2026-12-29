package pricing

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	defaultMetadataPageSize = 20
	maximumMetadataPageSize = 100
)

type snapshotCursor struct {
	Version    int    `json:"v"`
	VendorID   string `json:"vendor_id"`
	ObservedAt string `json:"observed_at"`
	SnapshotID string `json:"snapshot_id"`
}

// SnapshotMetadata pages snapshot headers, newest first. Rates are never
// copied into the page.
func (s *Store) SnapshotMetadata(ctx context.Context, query seam.PricingSnapshotMetadataQuery) (seam.PricingSnapshotMetadataPage, error) {
	if _, ok := s.source(query.VendorID); !ok {
		return seam.PricingSnapshotMetadataPage{}, fmt.Errorf("pricing: unsupported vendor")
	}
	limit := query.Limit
	if limit == 0 {
		limit = defaultMetadataPageSize
	}
	if limit < 1 || limit > maximumMetadataPageSize {
		return seam.PricingSnapshotMetadataPage{}, fmt.Errorf("pricing: metadata page limit must be between 1 and %d", maximumMetadataPageSize)
	}
	var cursor snapshotCursor
	var cursorAt time.Time
	if query.Cursor != "" {
		var err error
		cursor, cursorAt, err = decodeSnapshotCursor(query.Cursor, query.VendorID)
		if err != nil {
			return seam.PricingSnapshotMetadataPage{}, err
		}
	}
	items := make([]seam.PricingSnapshotMetadata, 0, limit+1)
	for _, snapshot := range s.mem.snapshotList(query.VendorID) {
		if query.Cursor != "" && !(snapshot.ObservedAt.Before(cursorAt) ||
			(snapshot.ObservedAt.Equal(cursorAt) && string(snapshot.SnapshotID) < cursor.SnapshotID)) {
			continue
		}
		items = append(items, seam.PricingSnapshotMetadata{SnapshotID: snapshot.SnapshotID, VendorID: snapshot.VendorID,
			SourceURL: snapshot.SourceURL, ContentSHA256: snapshot.ContentSHA256, ObservedAt: snapshot.ObservedAt,
			EffectiveDate: snapshot.EffectiveDate, ParserVersion: snapshot.ParserVersion,
			CalculationVersion: snapshot.CalculationVersion, Currency: snapshot.Currency, Rules: snapshot.Rules})
		if len(items) > limit {
			break
		}
	}
	page := seam.PricingSnapshotMetadataPage{VendorID: query.VendorID, Snapshots: items}
	if len(items) > limit {
		last := items[limit-1]
		page.Snapshots = items[:limit]
		var err error
		page.NextCursor, err = encodeSnapshotCursor(snapshotCursor{Version: 1, VendorID: query.VendorID,
			ObservedAt: stamp(last.ObservedAt), SnapshotID: string(last.SnapshotID)})
		return page, err
	}
	return page, nil
}

func decodeSnapshotCursor(value, vendor string) (snapshotCursor, time.Time, error) {
	invalid := func() (snapshotCursor, time.Time, error) {
		return snapshotCursor{}, time.Time{}, fmt.Errorf("%w: expected a current cursor for vendor %s", seam.ErrPricingMetadataCursor, vendor)
	}
	if len(value) > 2048 {
		return invalid()
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return invalid()
	}
	var cursor snapshotCursor
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cursor) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		cursor.Version != 1 || cursor.VendorID != vendor || cursor.SnapshotID == "" {
		return invalid()
	}
	at, err := time.Parse(time.RFC3339Nano, cursor.ObservedAt)
	if err != nil {
		return invalid()
	}
	return cursor, at.UTC(), nil
}

func encodeSnapshotCursor(cursor snapshotCursor) (string, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
