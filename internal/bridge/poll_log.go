package bridge

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pollingQuery is the one declaration of the routine reads the page repeats on a
// timer. Their per-request lines log under the poll debug module so an idle window
// stays quiet; mutating actions of the same schema (a model-choice save) are not polls.
func pollingQuery(env Envelope) bool {
	if env.Kind != KindQuery {
		return false
	}
	switch env.SchemaVersion {
	case seam.SchemaConversationFrames, seam.SchemaNoticeList, seam.SchemaInboxList,
		seam.DAGQuerySchema, seam.SchemaReviewQuery, seam.SchemaWebMCPState, seam.SchemaJobsList,
		SchemaAskUserPending, seam.SchemaAlertsRead, seam.SchemaGlobalWork, seam.SchemaContextStatus,
		seam.SchemaHostDiagnostics, seam.ChildResultCaptureRefusalSchema, seam.SchemaConfigRead, seam.SchemaUsageSummary:
		return true
	case seam.SchemaConversationModelChoice:
		var probe struct {
			Action string `json:"action"`
		}
		return json.Unmarshal(env.Payload, &probe) == nil && probe.Action == "read"
	}
	return false
}
