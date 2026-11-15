package usage

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type usageCursor struct {
	Version    int           `json:"version"`
	Scope      string        `json:"scope"`
	AdmittedAt time.Time     `json:"admitted_at"`
	AttemptID  seam.OpaqueID `json:"attempt_id"`
}

func queryScope(filter seam.UsageFilter, w calendarWindow) string {
	raw, _ := json.Marshal(struct {
		Filter     seam.UsageFilter
		Start, End time.Time
	}{filter, w.start, w.end})
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func readCursor(q seam.UsageSummaryRequest, scope string) (*usageCursor, error) {
	if q.Cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
	if err != nil {
		return nil, errors.New("invalid usage cursor")
	}
	var c usageCursor
	if json.Unmarshal(raw, &c) != nil || c.Version != 1 || c.Scope != scope || c.AdmittedAt.IsZero() || c.AttemptID == "" {
		return nil, errors.New("usage cursor scope or format changed; refresh first page")
	}
	return &c, nil
}

func writeCursor(last seam.UsageAttribution, scope string) string {
	raw, _ := json.Marshal(usageCursor{Version: 1, Scope: scope, AdmittedAt: last.AdmittedAt.UTC(), AttemptID: last.AttemptID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func behindCursor(a seam.UsageAttribution, after *usageCursor) bool {
	return after == nil || a.AdmittedAt.Before(after.AdmittedAt) ||
		(a.AdmittedAt.Equal(after.AdmittedAt) && a.AttemptID < after.AttemptID)
}
