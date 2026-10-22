package dag

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	conversationstore "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type workerTargetQuery interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}

// QualifyWorkerTargetTx reads the exact DAG target for an already accepted
// work invocation. The caller owns tx; this method never opens a transaction,
// checks parked-tool liveness, or authorizes the actor.
func (s *Store) QualifyWorkerTargetTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.DAGWorkerTarget{}, invalid("worker_transaction", "The worker target transaction is missing.")
	}
	return s.qualifyWorkerTarget(ctx, tx, id)
}

func (s *Store) qualifyWorkerTarget(ctx context.Context, q workerTargetQuery, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	return s.qualifyWorkerOrigin(ctx, q, id, false)
}

// QualifyReviewOriginTx preserves accepted provenance for post-result review.
// It grants no live worker control or permission to retry a DAG attempt.
func (s *Store) QualifyReviewOriginTx(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.DAGWorkerTarget{}, invalid("review_transaction", "The review origin transaction is missing.")
	}
	return s.qualifyWorkerOrigin(ctx, tx, id, true)
}

func (s *Store) qualifyWorkerOrigin(ctx context.Context, q workerTargetQuery, id seam.DAGWorkerIdentity, reviewOnly bool) (seam.DAGWorkerTarget, error) {
	var out seam.DAGWorkerTarget
	if id.OperationID == "" || id.StandingAgentID == "" || id.ConfigRevision.IsZero() ||
		id.Origin.Kind != "work" || id.Origin.Work == nil || id.Origin.Work.WorkOriginID == "" {
		return out, invalid("worker_identity", "The accepted worker identity is incomplete.")
	}
	w := id.Origin.Work
	var kind, resource, principal, standing, conversation, originOperation string
	var originJSON string
	err := q.QueryRow(ctx, `SELECT w.producer_kind,w.resource_id,w.principal_id,w.standing_agent_id,
 w.producer_conversation_id,w.operation_id,d.origin_json FROM work_origins w
 JOIN dispatch_intents d ON d.operation_id=? WHERE w.work_origin_id=?`, id.OperationID, w.WorkOriginID).Scan(
		&kind, &resource, &principal, &standing, &conversation, &originOperation, &originJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return out, invalid("worker_origin_missing", "The accepted worker origin is unavailable.")
	}
	if err != nil {
		return out, err
	}
	boundTx, ok := q.(conversationstore.StoreBoundWorkInvocationReader)
	if !ok {
		return out, invalid("worker_transaction", "The worker invocation transaction is not owned by the conversation ledger.")
	}
	qualified, err := s.conversations.ReadQualifiedWorkInvocationTx(ctx, boundTx, w.Producer, w.WorkOriginID, id.OperationID)
	if err != nil {
		return out, err
	}
	invocation := qualified.Invocation
	invocationID := string(invocation.InvocationID)
	invocationOperation := string(invocation.Accepted.OperationID)
	invocationSequence := int64(invocation.Sequence)
	if kind != producerKind || resource != string(w.Producer.ResourceID) ||
		principal != string(w.Producer.PrincipalID) || standing != string(w.Producer.StandingAgentID) ||
		conversation != string(w.Producer.ConversationID) || originOperation != string(w.OriginOperationID) ||
		invocationOperation != string(id.OperationID) || invocationID != string(w.InvocationID) {
		return out, invalid("worker_origin_scope", "The accepted worker identity does not match its durable origin.")
	}
	command, accepted := invocation.Command, invocation.Accepted
	var savedOrigin struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(originJSON), &savedOrigin) != nil || savedOrigin.Origin == nil || savedOrigin.Origin.Work == nil {
		return out, invalid("worker_origin_corrupt", "The accepted worker origin is invalid.")
	}
	acceptedRevision, parseErr := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if parseErr != nil || acceptedRevision == 0 || accepted.ConfigRevision.String() != id.ConfigRevision.String() {
		return out, invalid("worker_config_scope", "The accepted worker configuration revision is stale.")
	}
	if command.ExpectedConfigRevision != acceptedRevision {
		return out, invalid("worker_command_config_scope", "The accepted worker command configuration revision is inconsistent.")
	}
	if command.WorkOriginID != w.WorkOriginID || command.Target.ConversationID == "" {
		return out, invalid("worker_command_scope", "The accepted worker command is outside its durable origin.")
	}
	if accepted.OperationID != id.OperationID || accepted.State != seam.AcceptanceAccepted ||
		accepted.ConversationID != command.Target.ConversationID || accepted.StandingAgentID != command.Target.StandingAgentID {
		return out, invalid("worker_acceptance_scope", "The accepted worker envelope is outside its durable origin.")
	}
	if !sameWorkerOrigin(*savedOrigin.Origin, id.Origin) || savedOrigin.Endpoint != id.Origin.Endpoint {
		return out, invalid("worker_origin_scope", "The accepted worker origin is outside the supplied identity.")
	}
	var run, task, attempt, childJSON, attemptState, currentAttempt, taskRun string
	err = q.QueryRow(ctx, `SELECT a.run_id,a.task_id,a.attempt_id,a.child_json,a.state,
	 t.current_attempt_id,t.run_id
 FROM dag_attempts a
 JOIN dag_tasks t ON t.task_id=a.task_id AND t.run_id=a.run_id AND t.current_attempt_id=a.attempt_id
 WHERE a.work_origin_id=?`, string(w.WorkOriginID)).Scan(
		&run, &task, &attempt, &childJSON, &attemptState, &currentAttempt, &taskRun)
	if errors.Is(err, sql.ErrNoRows) {
		return out, invalid("worker_attempt_missing", "The current DAG worker attempt is unavailable.")
	}
	if err != nil {
		return out, err
	}
	if (!reviewOnly && terminalAttempt(attemptState)) || currentAttempt != attempt || taskRun != run {
		return out, invalid("worker_attempt_terminal", "The current DAG worker attempt is no longer active.")
	}
	if reviewOnly {
		var stopped bool
		if err := q.QueryRow(ctx, `SELECT stop_requested FROM dag_runs WHERE run_id=? AND principal_id=?`, run, principal).Scan(&stopped); err != nil {
			return out, err
		}
		if stopped {
			return out, invalid("review_run_stopped", "Review continuation is unavailable for a stopped run.")
		}
	}
	if childJSON == "" {
		return out, invalid("worker_child_missing", "The accepted child admission is missing.")
	}
	var admission seam.ChildAdmission
	if json.Unmarshal([]byte(childJSON), &admission) != nil {
		return out, invalid("worker_child_corrupt", "The accepted child admission is invalid.")
	}
	if admission.WorkOriginID != w.WorkOriginID || invocationSequence == 1 && admission.Child.ConversationID != command.Target.ConversationID ||
		admission.Child.StandingAgentID != command.Target.StandingAgentID ||
		admission.Child.StandingAgentID != accepted.StandingAgentID ||
		admission.Child.StandingAgentID != id.StandingAgentID || admission.Upstream == nil ||
		admission.Upstream.RunID != seam.OpaqueID(run) || admission.Upstream.TaskID != seam.OpaqueID(task) ||
		admission.Upstream.AttemptID != seam.OpaqueID(attempt) {
		return out, invalid("worker_child_scope", "The accepted child identity is outside the current DAG attempt.")
	}
	// Admission and command retain their original observations. The accepted
	// envelope carries this invocation's separately qualified execution head.
	out = seam.DAGWorkerTarget{
		RunID: seam.OpaqueID(run), TaskID: seam.OpaqueID(task), AttemptID: seam.OpaqueID(attempt),
		WorkOriginID: w.WorkOriginID, InvocationID: seam.OpaqueID(invocationID), OperationID: id.OperationID,
		PrincipalID: seam.OpaqueID(principal), StandingAgentID: admission.Child.StandingAgentID,
		ConfigRevision: acceptedRevision, Child: seam.ConversationCoordinate{ConversationID: accepted.ConversationID,
			StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration},
	}
	return out, nil
}

// Existing private entry point delegates to the conversation chain authority.
func validateWorkerContinuationChain(ctx context.Context, store *conversationstore.Store, q conversationstore.StoreBoundWorkInvocationReader, origin seam.OpaqueID, through int64, operation string, current seam.WorkDispatchCommand) error {
	var producer seam.WorkProducerIdentity
	if err := q.QueryRow(ctx, `SELECT producer_kind,resource_id,principal_id,standing_agent_id,producer_conversation_id FROM work_origins WHERE work_origin_id=?`, origin).Scan(&producer.Kind, &producer.ResourceID, &producer.PrincipalID, &producer.StandingAgentID, &producer.ConversationID); err != nil {
		return err
	}
	qualified, err := store.ReadQualifiedWorkInvocationTx(ctx, q, producer, origin, seam.OpaqueID(operation))
	if err != nil {
		return err
	}
	inv := qualified.Invocation
	if int64(inv.Sequence) != through || inv.Command.WorkOriginID != current.WorkOriginID || inv.Command.CommandID != current.CommandID || inv.Command.Target != current.Target {
		return invalid("worker_continuation_operation", "The accepted work command differs from its recorded continuation.")
	}
	return nil
}
