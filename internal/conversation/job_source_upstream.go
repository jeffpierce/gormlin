package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// jobUpstream names the DAG run, task and attempt a new command job belongs to, read from the work its tool call
// runs in. A DAG task's worker runs in a child work origin whose producer is the run (kind dag.run, resource id =
// run id) and whose durable admission carries the task and attempt (dag/admit_plan.go). The jobs-by-run index
// (jobs/run_index.go) and the run's evidence (runartifacts/evidence.go) find a run's command jobs only by this
// stamp; before it existed no job carried it, so no run listed its command output (gormlin_bugs:274).
//
// Only work whose own producer is the run is stamped. A child the worker spawns has the worker's turn as its
// producer and no DAG coordinate in its admission: the DAG neither admits, stops nor reports it, so its commands
// are not the run's. A wake into the worker's chat (a job result, review feedback) is its own work origin; it is
// not stamped either.
//
// Called at admission only (QualifyJobProducer); recovery re-qualifies with the inner qualifyJobProducer, which
// keeps a job's recorded upstream, so a job admitted before this stamp existed is never rewritten.
func (s *Store) jobUpstream(origin *seam.AcceptedOrigin, operation seam.OpaqueID) *seam.JobUpstream {
	if origin == nil || origin.Work == nil || origin.Work.Producer.Kind != seam.DAGRunWorkProducerKind || origin.Work.Producer.ResourceID == "" {
		return nil
	}
	work := origin.Work
	up := &seam.JobUpstream{RunID: work.Producer.ResourceID}
	rec, found, err := s.childOrigin(work.WorkOriginID)
	cause := ""
	switch {
	case err != nil:
		cause = "child_admission_unreadable: " + err.Error()
	case !found:
		cause = "child_admission_missing"
	case rec.Admission.Upstream == nil:
		cause = "child_admission_has_no_task"
	case rec.Admission.Upstream.RunID != up.RunID:
		cause = "child_admission_names_another_run"
	default:
		up.TaskID, up.AttemptID = rec.Admission.Upstream.TaskID, rec.Admission.Upstream.AttemptID
		return up
	}
	s.log.Warn("command job DAG task not known", "module", "conversation", "operation_id", operation, "work_origin_id", work.WorkOriginID,
		"run_id", up.RunID, "cause", cause, "effect", "the job is stamped with its run only; the run's evidence lists it without a task")
	return up
}
