package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateRunArtifactCallerTx repeats the caller and workspace qualification in
// the publication writer. It does not reinterpret the run's seed workspace as
// the accepted operation's workspace.
func (s *Store) ValidateRunArtifactCallerTx(ctx context.Context, _ *ledger.WriteTx, input seam.RunArtifactCaller) error {
	if s == nil {
		return invalid("artifact_writer", "The accepted artifact writer is unavailable.")
	}
	run, err := s.copyRun(input.RunID)
	if err != nil {
		return err
	}
	if run.Principal != string(input.PrincipalID) {
		return invalid("artifact_principal", "The run no longer matches its accepted principal.")
	}
	actor := seam.LiveControlActor{PrincipalID: input.PrincipalID, OperationID: input.OperationID, ToolCallID: input.ToolCallID,
		StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
	accepted, err := s.conversations.ReadAcceptedToolCallerTx(ctx, nil, actor)
	if err != nil {
		return err
	}
	if input.Origin.Kind == "work" && input.Origin.Work != nil {
		worker := seam.DAGWorkerIdentity{OperationID: input.OperationID, ToolCallID: input.ToolCallID, StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
		target, targetErr := s.QualifyWorkerTargetTx(ctx, nil, worker)
		if targetErr != nil {
			return targetErr
		}
		if target.RunID != input.RunID || target.PrincipalID != input.PrincipalID || target.TaskID != input.TaskID || target.AttemptID != input.AttemptID || target.WorkOriginID != input.WorkOriginID {
			return invalid("artifact_worker_lineage", "The accepted operation no longer matches its exact Jobs attempt.")
		}
	} else if err := s.requireParentLineage(ctx, run, accepted); err != nil {
		return err
	}
	if !sameRunWorkspace(run.Workspace, input.RunWorkspace) {
		return invalid("artifact_run_workspace_changed", "The immutable run workspace snapshot changed.")
	}
	if accepted.Workspace != nil {
		if input.Workspace == nil || input.Workspace.Selection != *accepted.Workspace || input.Workspace.ConfigRevision.String() != accepted.ConfigRevision.String() {
			return invalid("artifact_caller_workspace", "The publication workspace differs from the exact accepted caller workspace.")
		}
	}
	return nil
}

// requireParentLineage proves the accepted Prime operation is in the run's
// retained parent lineage.
func (s *Store) requireParentLineage(ctx context.Context, run *runDoc, accepted seam.Accepted) error {
	if accepted.StandingAgentID != run.Parent.StandingAgentID || accepted.ConversationID == "" {
		return invalid("artifact_parent_lineage", "The accepted Prime operation is outside the run's parent lineage.")
	}
	lineage, err := s.conversations.ReadInboxLineageWriteTx(ctx, nil, run.Parent)
	if err != nil {
		return err
	}
	for _, coordinate := range lineage {
		if coordinate.ConversationID == accepted.ConversationID {
			return nil
		}
	}
	return invalid("artifact_parent_lineage", "The accepted Prime operation is outside the run's parent lineage.")
}

func sameRunWorkspace(a, b *seam.DAGRunWorkspace) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Selection == b.Selection && a.ConfigRevision.String() == b.ConfigRevision.String()
}

// QualifyRunArtifactCaller binds a run selector to the currently accepted
// tool.started operation. DAG workers qualify through their exact recorded
// work-invocation chain; a Prime caller qualifies against the run's immutable
// parent conversation and standing-agent coordinates.
func (s *Store) QualifyRunArtifactCaller(ctx context.Context, input seam.RunArtifactCaller) (seam.RunArtifactCaller, error) {
	var out seam.RunArtifactCaller
	if s == nil || input.RunID == "" || input.OperationID == "" || input.ToolCallID == "" ||
		input.PrincipalID == "" || input.StandingAgentID == "" || input.ConfigRevision.IsZero() {
		return out, invalid("artifact_caller", "The accepted artifact caller is incomplete.")
	}
	run, err := s.copyRun(input.RunID)
	if err != nil {
		return out, invalid("artifact_run_missing", "The selected Jobs run is unavailable.")
	}
	if run.Principal != string(input.PrincipalID) {
		return out, invalid("artifact_run_principal", "The selected Jobs run belongs to another principal.")
	}
	actor := seam.LiveControlActor{PrincipalID: input.PrincipalID, OperationID: input.OperationID,
		ToolCallID: input.ToolCallID, StandingAgentID: input.StandingAgentID,
		ConfigRevision: input.ConfigRevision, Origin: input.Origin}
	var accepted seam.Accepted
	if input.Origin.Kind == "work" && input.Origin.Work != nil {
		worker := seam.DAGWorkerIdentity{OperationID: input.OperationID, ToolCallID: input.ToolCallID,
			StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
		target, err := s.qualifyWorkerOrigin(ctx, worker, true)
		if err != nil {
			return out, err
		}
		if target.RunID != input.RunID || target.PrincipalID != input.PrincipalID {
			return out, invalid("artifact_worker_run", "The accepted worker belongs to a different Jobs run.")
		}
		input.TaskID, input.AttemptID, input.WorkOriginID = target.TaskID, target.AttemptID, target.WorkOriginID
		if accepted, err = s.conversations.ReadAcceptedToolCaller(ctx, actor); err != nil {
			return out, err
		}
	} else {
		if accepted, err = s.conversations.ReadAcceptedToolCaller(ctx, actor); err != nil {
			return out, err
		}
		if err = s.requireParentLineage(ctx, run, accepted); err != nil {
			return out, err
		}
	}
	input.RunWorkspace = run.Workspace
	if accepted.Workspace != nil {
		input.Workspace = &seam.DAGRunWorkspace{Selection: *accepted.Workspace, ConfigRevision: input.ConfigRevision}
	}
	input.RunRevision = run.Revision
	return input, nil
}

var _ seam.RunArtifactCallerQualifier = (*Store)(nil)
