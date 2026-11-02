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
	)
}
