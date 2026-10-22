package seam

import (
	"encoding/json"
	"time"
)

type GoalHistorySection string
type GoalHistoryMode string

const (
	GoalHistoryAll         GoalHistorySection = "all"
	GoalHistorySpecs       GoalHistorySection = "specifications"
	GoalHistoryReceipts    GoalHistorySection = "receipts"
	GoalHistoryProgress    GoalHistorySection = "progress"
	GoalHistoryDecisions   GoalHistorySection = "continuations"
	GoalHistoryRecovery    GoalHistorySection = "continuation_recovery"
	GoalHistoryBudgets     GoalHistorySection = "budget_observations"
	GoalHistoryMemberships GoalHistorySection = "usage_memberships"
	GoalHistoryUnallocated GoalHistorySection = "unallocated_memberships"
	GoalHistoryChildren    GoalHistorySection = "children"
	GoalHistoryCancels     GoalHistorySection = "cancellations"
	GoalHistoryAccounting  GoalHistorySection = "completion_accounting"

	GoalHistoryDefaultRecords = 20
	GoalHistoryMaxRecords     = 100
	GoalHistoryDefaultBytes   = 32 << 10
	GoalHistoryMinBytes       = 1024
	GoalHistoryMaxBytes       = 64 << 10

	GoalHistoryRecordsMode     GoalHistoryMode = "records"
	GoalHistoryCatalogMode     GoalHistoryMode = "catalog"
	GoalHistoryUnavailableMode GoalHistoryMode = "unavailable"
)

// GoalHistorySections is the canonical traversal order. Within each source,
// pages read descending stable source row IDs, not inferred cross-source time.
func GoalHistorySections() []GoalHistorySection {
	return []GoalHistorySection{GoalHistoryAll, GoalHistorySpecs, GoalHistoryReceipts,
		GoalHistoryProgress, GoalHistoryDecisions, GoalHistoryRecovery, GoalHistoryBudgets,
		GoalHistoryMemberships, GoalHistoryUnallocated, GoalHistoryChildren,
		GoalHistoryCancels, GoalHistoryAccounting}
}

type GoalHistoryReadQuery struct {
	Section  GoalHistorySection `json:"section,omitempty"`
	Limit    int                `json:"limit,omitempty"`
	MaxBytes int                `json:"max_bytes,omitempty"`
	Cursor   string             `json:"cursor,omitempty"`
}

type GoalHistoryPage struct {
	Mode              GoalHistoryMode        `json:"mode"`
	GoalID            OpaqueID               `json:"goal_id,omitempty"`
	GoalRevision      uint64                 `json:"goal_revision,omitempty"`
	GoalState         GoalState              `json:"goal_state,omitempty"`
	ObservedAt        time.Time              `json:"observed_at"`
	Section           GoalHistorySection     `json:"section"`
	AvailableSections []GoalHistorySection   `json:"available_sections,omitempty"`
	Catalog           []GoalHistorySelection `json:"catalog,omitempty"`
	Records           []GoalHistoryRecord    `json:"records"`
	NextCursor        string                 `json:"next_cursor,omitempty"`
	Complete          bool                   `json:"complete"`
	Note              string                 `json:"note,omitempty"`
}

type GoalHistorySelection struct {
	GoalID   OpaqueID  `json:"goal_id"`
	Revision uint64    `json:"revision"`
	State    GoalState `json:"state"`
}

// JSON is the complete saved JSON value, compacted by the JSON encoder without
// dropping fields. An oversized value instead travels as exact UTF-8 fragments
// of those same encoded bytes. SHA256/TotalBytes describe the whole value.
type GoalHistoryRecord struct {
	Section       GoalHistorySection   `json:"section"`
	RecordID      string               `json:"record_id"`
	GoalRevision  uint64               `json:"goal_revision,omitempty"`
	RecordedAt    string               `json:"recorded_at,omitempty"`
	TotalBytes    int                  `json:"total_bytes"`
	SHA256        string               `json:"sha256"`
	JSON          json.RawMessage      `json:"json,omitempty"`
	Fragment      *GoalHistoryFragment `json:"fragment,omitempty"`
	RecordChanged bool                 `json:"record_changed,omitempty"`
}

type GoalHistoryFragment struct {
	OffsetBytes   int    `json:"offset_bytes"`
	Text          string `json:"text"`
	ReturnedBytes int    `json:"returned_bytes"`
	NextOffset    int    `json:"next_offset"`
	Complete      bool   `json:"complete"`
}
