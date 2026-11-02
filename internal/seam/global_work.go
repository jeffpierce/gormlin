package seam

import (
	"context"
	"time"
)

// SchemaGlobalWork is the page's query for the host's active work.
const SchemaGlobalWork = "gormlin.global-work.query.v1"

// GlobalWorkCounts is an authoritative host snapshot of active work. Errors
// stay absent until a bounded live error definition exists; historical rows
// are never presented as current failures.
type GlobalWorkCounts struct {
	Running      int       `json:"running"`
	Holds        int       `json:"holds"`
	Unobserved   int       `json:"unobserved"`
	AsOf         time.Time `json:"as_of"`
	Scope        string    `json:"scope"`
	Completeness string    `json:"completeness"`
	// Operations contains only currently qualified conversation work. Retained
	// unresolved rows and command jobs are not cancellable conversation owners.
	Operations []ActiveWorkItem `json:"operations"`
}

type GlobalWorkReader interface {
	GlobalWorkCounts(context.Context) (GlobalWorkCounts, error)
}
