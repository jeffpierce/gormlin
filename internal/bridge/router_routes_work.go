package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Router) routeForWork(schema string) routeHandler {
	switch schema {
	case seam.DAGRunSummariesQuerySchema:
		return r.routeDAGRunSummaries
	case seam.DAGLogExportSchema:
		return r.routeDAGLogExport
	case seam.DAGQuerySchema, seam.DAGCreateSchema, seam.DAGControlSchema, seam.DAGHoldRulingSchema:
		return r.routeDAG
	case SchemaJobsList, SchemaJobsStatus, SchemaJobsOutput, SchemaJobsCancel, SchemaJobsHeldResults, SchemaJobsHeldResultResolve, seam.SchemaJobsActions, seam.SchemaJobsGoalChoices, seam.SchemaJobsGoalTag, seam.SchemaJobsResolveResources:
		return r.routeJobs
	case SchemaJobsArchive, SchemaJobsUnarchive, SchemaJobsDelete, SchemaJobsArchived, SchemaJobsArchivedPage, SchemaJobsArchivedChildReview:
		return r.routeJobFiles
	case SchemaStorage:
		return r.routeStorage
	case SchemaOrphanInspect, SchemaOrphanRelease, SchemaNativeOrphanAbandon:
		return r.routeOrphan
	case SchemaGlobalWork:
		return r.routeGlobalWork
	case SchemaPolicyParksRead, SchemaPolicyParkRule:
		return r.routePolicyParks
	case seam.WorkerRosterSchema:
		return r.routeWorkerRoster
	case SchemaContextStatus:
		return r.routeContextStatus
	case seam.SchemaTeamsRead, seam.SchemaTeamsSend, seam.SchemaTeamsMarkRead, seam.SchemaTeamsRecover, seam.SchemaTeamsChannelsList, seam.SchemaTeamsChannelsManage:
		return r.routeTeams
	case seam.SchemaReviewQuery, seam.SchemaReviewCommand:
		return r.routeReview
	case seam.SchemaRunReviewCapture:
		return r.routeRunReviewCapture
	case seam.RunArtifactsQuerySchema, seam.RunArtifactsOpenSchema:
		return r.routeRunArtifacts
	case seam.HeartbeatControlSchema:
		return r.routeHeartbeat
	}
	return nil
}
