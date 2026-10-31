package seam

import (
	"context"
	"time"
)

// Groups retain exact attribution buckets; no account/lane axis is erased.
type UsageGroup struct {
	ID        string        `json:"id"`
	Totals    UsageTotals   `json:"totals"`
	Buckets   []UsageBucket `json:"buckets"`
	StartedAt *time.Time    `json:"started_at"`
	EndedAt   *time.Time    `json:"ended_at"`
}

// Live is separately captured current-host state, not part of the usage history.
type UsageLiveProjection struct {
	AsOf             time.Time             `json:"as_of"`
	Scope            string                `json:"scope"`
	ActiveSessions   *int                  `json:"active_sessions"`
	ActiveOperations *int                  `json:"active_operations"`
	SelectedBinding  *BindingCoordinate    `json:"selected_binding"`
	SelectedMetadata *UsageBindingMetadata `json:"selected_metadata"`
	Reason           string                `json:"reason"`
}

type UsageLiveReader interface {
	ActiveUsage(context.Context, UsageFilter, OpaqueID) (UsageLiveProjection, error)
}
