package dag

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateRunArtifactCallerTx repeats the caller and workspace qualification in
// the publication writer. It does not reinterpret the run's seed workspace as
// the accepted operation's workspace.
func (s *Store) ValidateRunArtifactCallerTx(ctx context.Context, tx *ledger.WriteTx, input seam.RunArtifactCaller) error {
	if s == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return invalid("artifact_writer", "The accepted artifact writer is unavailable.")
	}
	var principal, parent, standing, parentHead string
	var parentGeneration int
	if err := tx.QueryRow(ctx, `SELECT principal_id,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation FROM dag_runs WHERE run_id=?`, string(input.RunID)).Scan(&principal, &parent, &standing, &parentHead, &parentGeneration); err != nil {
		return err
	}
	if principal != string(input.PrincipalID) {
		return invalid("artifact_principal", "The run no longer matches its accepted principal.")
	}
	actor := seam.LiveControlActor{PrincipalID: input.PrincipalID, OperationID: input.OperationID, ToolCallID: input.ToolCallID,
		StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
	accepted, err := s.conversations.ReadAcceptedToolCallerTx(ctx, tx, actor)
	if err != nil {
		return err
	}
	if input.Origin.Kind == "work" && input.Origin.Work != nil {
		worker := seam.DAGWorkerIdentity{OperationID: input.OperationID, ToolCallID: input.ToolCallID, StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
		target, targetErr := s.QualifyWorkerTargetTx(ctx, tx, worker)
		if targetErr != nil {
			return targetErr
		}
		if target.RunID != input.RunID || target.PrincipalID != input.PrincipalID || target.TaskID != input.TaskID || target.AttemptID != input.AttemptID || target.WorkOriginID != input.WorkOriginID {
			return invalid("artifact_worker_lineage", "The accepted operation no longer matches its exact Jobs attempt.")
		}
	} else {
		lineage, lineageErr := s.conversations.ReadInboxLineageWriteTx(ctx, tx, seam.ConversationCoordinate{ConversationID: seam.OpaqueID(parent), StandingAgentID: seam.OpaqueID(standing), HeadID: seam.OpaqueID(parentHead), Generation: parentGeneration})
		if lineageErr != nil {
			return lineageErr
		}
		if accepted.StandingAgentID != seam.OpaqueID(standing) || accepted.ConversationID == "" {
			return invalid("artifact_parent_lineage", "The accepted Prime operation is outside the run's parent lineage.")
		}
		found := false
		for _, coordinate := range lineage {
			if coordinate.ConversationID == accepted.ConversationID {
				found = true
				break
			}
		}
		if !found {
			return invalid("artifact_parent_lineage", "The accepted Prime operation is outside the run's parent lineage.")
		}
	}
	seed, err := s.readRunWorkspace(ctx, tx, input.RunID)
	if err != nil {
		return err
	}
	if !sameRunWorkspace(seed, input.RunWorkspace) {
		return invalid("artifact_run_workspace_changed", "The immutable run workspace snapshot changed.")
	}
	if accepted.Workspace != nil {
		if input.Workspace == nil || input.Workspace.Selection != *accepted.Workspace || input.Workspace.ConfigRevision.String() != accepted.ConfigRevision.String() {
			return invalid("artifact_caller_workspace", "The publication workspace differs from the exact accepted caller workspace.")
		}
	}
	return nil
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
	if s == nil || s.ledger == nil || input.RunID == "" || input.OperationID == "" || input.ToolCallID == "" ||
		input.PrincipalID == "" || input.StandingAgentID == "" || input.ConfigRevision.IsZero() {
		return out, invalid("artifact_caller", "The accepted artifact caller is incomplete.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	if !tx.BelongsTo(s.ledger) {
		return out, invalid("artifact_transaction", "The artifact caller read is outside the Jobs ledger.")
	}
	var principal, parentConversation, parentStanding, parentHead string
	var revision int64
	var parentGeneration int
	if err := tx.QueryRow(ctx, `SELECT principal_id,parent_conversation_id,parent_standing_agent_id,parent_head_id,parent_generation,revision
		FROM dag_runs WHERE run_id=?`, string(input.RunID)).Scan(&principal, &parentConversation, &parentStanding, &parentHead, &parentGeneration, &revision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, invalid("artifact_run_missing", "The selected Jobs run is unavailable.")
		}
		return out, err
	}
	if principal != string(input.PrincipalID) {
		return out, invalid("artifact_run_principal", "The selected Jobs run belongs to another principal.")
	}
	actor := seam.LiveControlActor{PrincipalID: input.PrincipalID, OperationID: input.OperationID,
		ToolCallID: input.ToolCallID, StandingAgentID: input.StandingAgentID,
		ConfigRevision: input.ConfigRevision, Origin: input.Origin}
	var accepted seam.Accepted
	if input.Origin.Kind == "work" && input.Origin.Work != nil {
		worker := seam.DAGWorkerIdentity{OperationID: input.OperationID, ToolCallID: input.ToolCallID,
			StandingAgentID: input.StandingAgentID, ConfigRevision: input.ConfigRevision, Origin: input.Origin}
		target, err := s.qualifyWorkerOrigin(ctx, tx, worker, true)
		if err != nil {
			return out, err
		}
		if target.RunID != input.RunID || target.PrincipalID != input.PrincipalID {
			return out, invalid("artifact_worker_run", "The accepted worker belongs to a different Jobs run.")
		}
		input.TaskID, input.AttemptID, input.WorkOriginID = target.TaskID, target.AttemptID, target.WorkOriginID
		accepted, err = s.conversations.ReadAcceptedToolCaller(ctx, actor)
		if err != nil {
			return out, err
		}
	} else {
		accepted, err = s.conversations.ReadAcceptedToolCaller(ctx, actor)
		if err != nil {
			return out, err
		}
		if accepted.StandingAgentID != seam.OpaqueID(parentStanding) {
			return out, invalid("artifact_parent_scope", "The accepted Prime operation is not attached to this Jobs run's parent conversation.")
		}
		lineage, lineageErr := s.conversations.ReadInboxLineageReadTx(ctx, tx, seam.ConversationCoordinate{ConversationID: seam.OpaqueID(parentConversation), StandingAgentID: seam.OpaqueID(parentStanding), HeadID: seam.OpaqueID(parentHead), Generation: parentGeneration})
		if lineageErr != nil {
			return out, lineageErr
		}
		found := false
		for _, coordinate := range lineage {
			if coordinate.ConversationID == accepted.ConversationID {
				found = true
				break
			}
		}
		if !found {
			return out, invalid("artifact_parent_scope", "The accepted Prime operation is outside this Jobs run's retained parent lineage.")
		}
	}
	workspace, err := s.readRunWorkspace(ctx, tx, input.RunID)
	if err != nil {
		return out, err
	}
	input.RunWorkspace = workspace
	if accepted.Workspace != nil {
		input.Workspace = &seam.DAGRunWorkspace{Selection: *accepted.Workspace, ConfigRevision: input.ConfigRevision}
	}
	input.RunRevision = revision
	return input, nil
}

var _ seam.RunArtifactCallerQualifier = (*Store)(nil)
