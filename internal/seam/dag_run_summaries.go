package seam

import "context"

const (
	DAGRunSummariesQuerySchema = "gormlin.dag.run_summaries.query.v1"
	DAGRunSummariesPageSchema  = "gormlin.dag.run_summaries.page.v1"
)

type DAGRunSummariesQuery struct {
	BeforeRunID    OpaqueID        `json:"before_run_id,omitempty"`
	BeforeSequence int64           `json:"before_sequence,omitempty"`
	Endpoint       SurfaceEndpoint `json:"-"`
}

type DAGRunSummariesState string

const (
	DAGRunSummariesReady      DAGRunSummariesState = "ready"
	DAGRunSummariesLoading    DAGRunSummariesState = "loading"
	DAGRunSummariesIncomplete DAGRunSummariesState = "incomplete"
)

type DAGRunSummariesPage struct {
	State              DAGRunSummariesState `json:"state"`
	Cause              string               `json:"cause,omitempty"`
	AuthorityFallback  bool                 `json:"authority_fallback,omitempty"`
	Runs               []DAGRunSummary      `json:"runs"`
	HasMore            bool                 `json:"has_more"`
	NextBeforeSequence int64                `json:"next_before_sequence,omitempty"`
	NextBeforeRunID    OpaqueID             `json:"next_before_run_id,omitempty"`
}

type DAGRunSummariesReader interface {
	QueryDAGRunSummaries(context.Context, DAGRunSummariesQuery) (DAGRunSummariesPage, error)
}
