package bridge

import "github.com/jeffpierce/gormlin/internal/seam"

// pollingQuery is the one declaration of the routine reads the page still repeats on a timer.
// Their per-request lines log under the poll debug module so an idle window stays quiet. A read
// leaves this list in the same change that moves it to a host push (seam.StateChanged): the
// conversation frames, notices, model choice and inbox reads are push-driven and are not here.
func pollingQuery(env Envelope) bool {
	if env.Kind != KindQuery {
		return false
	}
	switch env.SchemaVersion {
	case seam.DAGQuerySchema, seam.SchemaReviewQuery, seam.SchemaWebMCPState, seam.SchemaJobsList,
		SchemaAskUserPending, seam.SchemaAlertsRead, seam.SchemaGlobalWork, seam.SchemaContextStatus,
		seam.SchemaHostDiagnostics, seam.ChildResultCaptureRefusalSchema, seam.SchemaConfigRead, seam.SchemaUsageSummary:
		return true
	}
	return false
}
