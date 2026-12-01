package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "dag",
			Pkg:     seamPkg,
			Roots:   []string{"DAGQuery", "DAGRunSummariesQuery", "DAGRunSummariesPage", "DAGCreateCommand", "DAGTaskCommand", "DAGHoldRulingCommand", "DAGSnapshot", "DAGMutation", "DAGHoldMutation", "DAGRunStopCommand", "DAGLogExportCommand", "DAGLogExportReceipt"},
			Schemas: []string{"DAGQuerySchema", "DAGRunSummariesQuerySchema", "DAGRunSummariesPageSchema", "DAGCreateSchema", "DAGControlSchema", "DAGSnapshotSchema", "DAGMutationSchema", "DAGHoldRulingSchema", "DAGHoldMutationSchema", "DAGLogExportSchema", "DAGLogExportedSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "jobs",
			Pkg:     seamPkg,
			Roots:   []string{"JobsListRequest", "JobTarget", "JobOutputQuery", "JobActionPageQuery", "JobActionPage", "JobCancelCommand", "JobResolveResourcesCommand", "JobAdmission", "JobList", "JobStatus", "JobOutputPage", "JobCancelAdmission", "JobGoalChoicesRequest", "JobGoalChoices", "JobGoalTagRequest", "GoalJobTagReceipt", "HeldJobResultsRequest", "HeldJobResultResolveRequest", "HeldJobResultList", "HeldJobResultResolveReply"},
			Schemas: []string{"SchemaJobsList", "SchemaJobsStatus", "SchemaJobsOutput", "SchemaJobsActions", "SchemaJobsCancel", "SchemaJobsResolveResources", "SchemaJobsGoalChoices", "SchemaJobsGoalTag", "SchemaJobsHeldResults", "SchemaJobsHeldResultResolve"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "jobFiles",
			Pkg:     seamPkg,
			Roots:   []string{"JobFileRequest", "JobFileReceipt", "ArchivedJobList", "ArchivedChildReviewReply", "ArchivedJobPageRequest", "ArchivedJobPage"},
			Schemas: []string{"SchemaJobsArchive", "SchemaJobsUnarchive", "SchemaJobsDelete", "SchemaJobsArchived", "SchemaJobsArchivedPage", "SchemaJobsArchivedChildReview"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name: "review",
			Pkg:  seamPkg,
			Roots: []string{
				"ReviewQuery", "ReviewCommand", "ReviewReply", "ReviewActionReceipt", "RunReviewCaptureCommand", "RunReviewCaptureReply",
				"RunArtifactsQuery", "RunArtifactsReply", "RunArtifactsOpenCommand", "RunArtifactsOpenReceipt",
			},
			Schemas: []string{"SchemaReviewQuery", "SchemaReviewCommand", "SchemaRunReviewCapture", "RunArtifactsQuerySchema", "RunArtifactsOpenSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "plan",
			Pkg:     seamPkg,
			Roots:   []string{"PlanStateRequest", "ConversationPlanState", "PlanDecision", "PlanDecided"},
			Schemas: []string{"SchemaPlanState", "SchemaPlanDecide"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "goals",
			Pkg:     seamPkg,
			Roots:   []string{"GoalsRequest", "GoalReadReply", "GoalCommandOutcome"},
			Schemas: []string{"SchemaGoalsRead", "SchemaGoalsApply"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name: "goalEfficiency",
			Pkg:  seamPkg,
			Roots: []string{
				"GoalEfficiencyRubricRequest", "GoalEfficiencyAcceptanceRequest", "GoalEfficiencyAssessRequest", "GoalEfficiencyHistoryQuery",
				"GoalEfficiencyRubricVersion", "GoalEfficiencyAcceptanceEvent", "GoalEfficiencyAssessment", "GoalEfficiencyHistoryReply",
			},
			Schemas: []string{"SchemaGoalEfficiencyRubric", "SchemaGoalEfficiencyAcceptance", "SchemaGoalEfficiencyAssess", "SchemaGoalEfficiencyHistory"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "heartbeat",
			Pkg:     seamPkg,
			Roots:   []string{"HeartbeatControlRequest", "HeartbeatControlReply"},
			Schemas: []string{"HeartbeatControlSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "globalWork",
			Pkg:     seamPkg,
			Roots:   []string{"GlobalWorkCounts"},
			Schemas: []string{"SchemaGlobalWork"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "liveControl",
			Pkg:     seamPkg,
			Roots:   []string{"LiveControlRequest", "LiveControlReply"},
			Schemas: []string{"SchemaLiveControlQuery", "SchemaLiveControlCommand", "SchemaLiveControlRead", "SchemaLiveControlHistory"},
			Open:    []string{"OpaqueID"},
		},
	)
}
