package seam

import (
	"context"
	"time"
)

// SchemaGlobalWork is the page's query for the host's active work.
const SchemaGlobalWork = "gormlin.global-work.query.v1"

// GlobalWorkCounts is a bounded host snapshot of active work. Issues identify
// unavailable dependencies; the counts are only the successfully observed subset.
type GlobalWorkCounts struct {
	Running      int       `json:"running"`
	Holds        int       `json:"holds"`
	Unobserved   int       `json:"unobserved"`
	AsOf         time.Time `json:"as_of"`
	Scope        string    `json:"scope"`
	Completeness string    `json:"completeness"`
	// Operations contains only currently qualified conversation work. Retained
	// unresolved rows and command jobs are not cancellable conversation owners.
	Operations []ActiveWorkItem  `json:"operations"`
	Issues     []GlobalWorkIssue `json:"issues,omitempty"`
}

// GlobalWorkIssue names one unavailable current-work observation source.
type GlobalWorkIssue struct {
	Reader  string   `json:"reader"`
	AgentID OpaqueID `json:"agent_id,omitempty"`
	Cause   string   `json:"cause"`
	Closing bool     `json:"closing,omitempty"`
}

type GlobalWorkReader interface {
	GlobalWorkCounts(context.Context) (GlobalWorkCounts, error)
}
