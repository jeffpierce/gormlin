package pricing

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	defaultMetadataPageSize = 20
	maximumMetadataPageSize = 100
	orderedSnapshotTime     = `CASE WHEN substr(observed_at,20,1)='.' THEN
		substr(observed_at,1,19) || '.' || substr(substr(observed_at,21,instr(substr(observed_at,21),'Z')-1) || '000000000',1,9) || 'Z'
		ELSE substr(observed_at,1,19) || '.000000000Z' END`
)

type snapshotCursor struct {
	Version    int    `json:"v"`
	VendorID   string `json:"vendor_id"`
	ObservedAt string `json:"observed_at"`
	SnapshotID string `json:"snapshot_id"`
}

// SnapshotMetadata reads only snapshot headers. Rate JSON is never selected
// or decoded by this paged history path.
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
	var cursorTime string
	if query.Cursor != "" {
		var err error
		cursor, cursorTime, err = decodeSnapshotCursor(query.Cursor, query.VendorID)
		if err != nil {
			return seam.PricingSnapshotMetadataPage{}, err
		}
	}

	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingSnapshotMetadataPage{}, err
	}
	defer tx.Close()

	querySQL := `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency
		FROM pricing_snapshots WHERE vendor_id=? ORDER BY ` + orderedSnapshotTime + ` DESC,snapshot_id DESC LIMIT ?`
	args := []any{query.VendorID, limit + 1}
	if query.Cursor != "" {
		querySQL = `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency
			FROM pricing_snapshots WHERE vendor_id=? AND (` + orderedSnapshotTime + ` < ? OR (` + orderedSnapshotTime + ` = ? AND snapshot_id < ?))
			ORDER BY ` + orderedSnapshotTime + ` DESC,snapshot_id DESC LIMIT ?`
		args = []any{query.VendorID, cursorTime, cursorTime, cursor.SnapshotID, limit + 1}
	}
	rows, err := tx.Query(ctx, querySQL, args...)
	if err != nil {
		return seam.PricingSnapshotMetadataPage{}, err
	}
	defer rows.Close()
	items := make([]seam.PricingSnapshotMetadata, 0, limit+1)
	observedStrings := make([]string, 0, limit+1)
	for rows.Next() {
		var item seam.PricingSnapshotMetadata
		var observed string
		if err = rows.Scan(&item.SnapshotID, &item.VendorID, &item.SourceURL, &item.ContentSHA256, &observed,
			&item.EffectiveDate, &item.ParserVersion, &item.CalculationVersion, &item.Currency); err != nil {
			return seam.PricingSnapshotMetadataPage{}, err
		}
		item.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
		if err != nil {
			return seam.PricingSnapshotMetadataPage{}, fmt.Errorf("pricing: stored snapshot time invalid")
		}
		items = append(items, item)
		observedStrings = append(observedStrings, observed)
	}
	if err = rows.Err(); err != nil {
		return seam.PricingSnapshotMetadataPage{}, err
	}
	page := seam.PricingSnapshotMetadataPage{VendorID: query.VendorID, Snapshots: items}
	if len(items) > limit {
		last := items[limit-1]
		page.Snapshots = items[:limit]
		page.NextCursor, err = encodeSnapshotCursor(snapshotCursor{
			Version: 1, VendorID: query.VendorID,
			ObservedAt: observedStrings[limit-1], SnapshotID: string(last.SnapshotID),
		})
	}
	return page, err
}

func (s *Store) latestSnapshotHeaderTx(ctx context.Context, tx *ledger.ReadTx, vendor string) (seam.PricingSnapshot, error) {
	var snapshot seam.PricingSnapshot
	var observed string
	err := tx.QueryRow(ctx, `SELECT snapshot_id,vendor_id,source_url,content_sha256,observed_at,effective_date,parser_version,calculation_version,currency
		FROM pricing_snapshots WHERE vendor_id=? ORDER BY `+orderedSnapshotTime+` DESC,snapshot_id DESC LIMIT 1`, vendor).Scan(
		&snapshot.SnapshotID, &snapshot.VendorID, &snapshot.SourceURL, &snapshot.ContentSHA256, &observed,
		&snapshot.EffectiveDate, &snapshot.ParserVersion, &snapshot.CalculationVersion, &snapshot.Currency)
	if err != nil {
		return seam.PricingSnapshot{}, err
	}
	snapshot.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	if err != nil {
		return seam.PricingSnapshot{}, fmt.Errorf("pricing: stored snapshot time invalid")
	}
	return snapshot, nil
}

func decodeSnapshotCursor(value, vendor string) (snapshotCursor, string, error) {
	invalid := func() (snapshotCursor, string, error) {
		return snapshotCursor{}, "", fmt.Errorf("%w: expected a current cursor for vendor %s", seam.ErrPricingMetadataCursor, vendor)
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
	return cursor, at.UTC().Format("2006-01-02T15:04:05.000000000Z"), nil
}

func encodeSnapshotCursor(cursor snapshotCursor) (string, error) {
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
