package main

func init() {
	surfaces = append(surfaces,
		Surface{
			Name:    "dag",
			Pkg:     seamPkg,
			Roots:   []string{"DAGQuery", "DAGCreateCommand", "DAGTaskCommand", "DAGHoldRulingCommand", "DAGSnapshot", "DAGMutation", "DAGHoldMutation", "DAGRunStopCommand", "DAGLogExportCommand", "DAGLogExportReceipt"},
			Schemas: []string{"DAGQuerySchema", "DAGCreateSchema", "DAGControlSchema", "DAGSnapshotSchema", "DAGMutationSchema", "DAGHoldRulingSchema", "DAGHoldMutationSchema", "DAGLogExportSchema", "DAGLogExportedSchema"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "jobs",
			Pkg:     seamPkg,
			Roots:   []string{"JobsListRequest", "JobTarget", "JobOutputQuery", "JobCancelCommand", "JobList", "JobStatus", "JobOutputPage", "JobCancelAdmission"},
			Schemas: []string{"SchemaJobsList", "SchemaJobsStatus", "SchemaJobsOutput", "SchemaJobsCancel"},
			Open:    []string{"OpaqueID"},
		},
		Surface{
			Name:    "jobFiles",
			Pkg:     seamPkg,
			Roots:   []string{"JobFileRequest", "JobFileReceipt", "ArchivedJobList"},
			Schemas: []string{"SchemaJobsArchive", "SchemaJobsUnarchive", "SchemaJobsDelete", "SchemaJobsArchived"},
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
	)
}
