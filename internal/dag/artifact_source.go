package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyRunArtifactCaller binds a run selector to the currently accepted
// tool.started operation. A DAG worker publishes to the run, task and attempt
// it was admitted for; any other accepted caller publishes to the run it names.
func (s *Store) QualifyRunArtifactCaller(ctx context.Context, input seam.RunArtifactCaller) (seam.RunArtifactCaller, error) {
	var out seam.RunArtifactCaller
	if s == nil || input.RunID == "" || input.OperationID == "" || input.ToolCallID == "" ||
		input.StandingAgentID == "" || input.ConfigRevision.IsZero() {
		return out, invalid("artifact_caller", "The accepted artifact caller is incomplete.")
	}
	run, err := s.copyRun(input.RunID)
	if err != nil {
		return out, invalid("artifact_run_missing", "The selected Jobs run is unavailable.")
	}
	actor := seam.LiveControlActor{PrincipalID: input.PrincipalID, OperationID: input.OperationID,
		ToolCallID: input.ToolCallID, StandingAgentID: input.StandingAgentID,
		ConfigRevision: input.ConfigRevision, Origin: input.Origin}
	if input.Origin.Kind == "work" && input.Origin.Work != nil {
		worker := seam.DAGWorkerIdentity{OperationID: input.OperationID, ToolCallID: input.ToolCallID,
			StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
		target, err := s.qualifyWorkerOrigin(ctx, worker, true)
		if err != nil {
			return out, err
		}
		if target.RunID != input.RunID {
			return out, invalid("artifact_worker_run", "The accepted worker belongs to a different Jobs run.")
		}
		input.TaskID, input.AttemptID, input.WorkOriginID = target.TaskID, target.AttemptID, target.WorkOriginID
	}
	accepted, err := s.conversations.ReadAcceptedToolCaller(ctx, actor)
	if err != nil {
		return out, err
	}
	input.RunWorkspace = run.Workspace
	if accepted.Workspace != nil {
		input.Workspace = &seam.DAGRunWorkspace{Selection: *accepted.Workspace, ConfigRevision: input.ConfigRevision}
	}
	input.RunRevision = run.Revision
	return input, nil
}

var _ seam.RunArtifactCallerQualifier = (*Store)(nil)
