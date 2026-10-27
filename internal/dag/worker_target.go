package dag

import (
	"context"
	"strconv"

	conversationstore "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyWorkerTargetTx reads the exact DAG target for an already accepted
// work invocation. It never checks parked-tool liveness or authorizes the
// actor. The transaction parameter is retired and ignored.
func (s *Store) QualifyWorkerTargetTx(ctx context.Context, _ *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	if s == nil {
		return seam.DAGWorkerTarget{}, invalid("worker_store", "The DAG store is missing.")
	}
	return s.qualifyWorkerOrigin(ctx, id, false)
}

func (s *Store) qualifyWorkerTarget(ctx context.Context, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	return s.qualifyWorkerOrigin(ctx, id, false)
}

// QualifyReviewOriginTx preserves accepted provenance for post-result review.
// It grants no live worker control or permission to retry a DAG attempt.
func (s *Store) QualifyReviewOriginTx(ctx context.Context, _ *ledger.WriteTx, id seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error) {
	if s == nil {
		return seam.DAGWorkerTarget{}, invalid("review_store", "The DAG store is missing.")
	}
	return s.qualifyWorkerOrigin(ctx, id, true)
}

// runOfOrigin returns a private copy of the run whose attempt owns origin.
func (s *Store) runOfOrigin(origin seam.OpaqueID) (*runDoc, error) {
	var found *runDoc
	err := s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if _, a := r.attemptByOrigin(origin); a != nil {
				c, err := cloneRun(r)
				found = c
				return err
			}
		}
		return nil
	})
	return found, err
}

func (s *Store) qualifyWorkerOrigin(ctx context.Context, id seam.DAGWorkerIdentity, reviewOnly bool) (seam.DAGWorkerTarget, error) {
	var out seam.DAGWorkerTarget
	if id.OperationID == "" || id.StandingAgentID == "" || id.ConfigRevision.IsZero() ||
		id.Origin.Kind != "work" || id.Origin.Work == nil || id.Origin.Work.WorkOriginID == "" {
		return out, invalid("worker_identity", "The accepted worker identity is incomplete.")
	}
	w := id.Origin.Work
	run, err := s.runOfOrigin(w.WorkOriginID)
	if err != nil {
		return out, err
	}
	if run == nil {
		return out, invalid("worker_attempt_missing", "The current DAG worker attempt is unavailable.")
	}
	task, attempt := run.attemptByOrigin(w.WorkOriginID)
	if task.Current != attempt.ID {
		return out, invalid("worker_attempt_terminal", "The current DAG worker attempt is no longer active.")
	}
	if w.Producer.Kind != producerKind || w.Producer.ResourceID != run.RunID || w.Producer.PrincipalID != seam.OpaqueID(run.Principal) ||
		w.Producer.StandingAgentID != run.Parent.StandingAgentID || w.Producer.ConversationID != run.Parent.ConversationID {
		return out, invalid("worker_origin_scope", "The accepted worker identity does not match its origin.")
	}
	qualified, err := s.conversations.ReadQualifiedWorkInvocationTx(ctx, nil, w.Producer, w.WorkOriginID, id.OperationID)
	if err != nil {
		return out, err
	}
	invocation := qualified.Invocation
	command, accepted := invocation.Command, invocation.Accepted
	if invocation.InvocationID != w.InvocationID || accepted.OperationID != id.OperationID {
		return out, invalid("worker_origin_scope", "The accepted worker identity does not match its invocation.")
	}
	savedAccepted, savedOrigin, savedEndpoint, err := s.joinAcceptedDispatch(ctx, id.OperationID)
	if err != nil {
		return out, err
	}
	if savedOrigin == nil || savedOrigin.Work == nil || !sameWorkerOrigin(*savedOrigin, id.Origin) || savedEndpoint != id.Origin.Endpoint ||
		savedOrigin.Work.OriginOperationID != w.OriginOperationID {
		return out, invalid("worker_origin_scope", "The accepted worker origin is outside the supplied identity.")
	}
	acceptedRevision, parseErr := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if parseErr != nil || acceptedRevision == 0 || accepted.ConfigRevision.String() != id.ConfigRevision.String() || savedAccepted.ConfigRevision.String() != id.ConfigRevision.String() {
		return out, invalid("worker_config_scope", "The accepted worker configuration revision is stale.")
	}
	if command.ExpectedConfigRevision != acceptedRevision {
		return out, invalid("worker_command_config_scope", "The accepted worker command configuration revision is inconsistent.")
	}
	if command.WorkOriginID != w.WorkOriginID || command.Target.ConversationID == "" {
		return out, invalid("worker_command_scope", "The accepted worker command is outside its origin.")
	}
	if accepted.State != seam.AcceptanceAccepted || accepted.ConversationID != command.Target.ConversationID || accepted.StandingAgentID != command.Target.StandingAgentID {
		return out, invalid("worker_acceptance_scope", "The accepted worker envelope is outside its origin.")
	}
	if !reviewOnly && terminalAttempt(attempt.State) {
		return out, invalid("worker_attempt_terminal", "The current DAG worker attempt is no longer active.")
	}
	if reviewOnly && run.StopRequested {
		return out, invalid("review_run_stopped", "Review continuation is unavailable for a stopped run.")
	}
	ad := attempt.Admission
	if ad == nil {
		return out, invalid("worker_child_missing", "The accepted child admission is missing.")
	}
	if ad.WorkOriginID != w.WorkOriginID || invocation.Sequence == 1 && ad.Child.ConversationID != command.Target.ConversationID ||
		ad.Child.StandingAgentID != command.Target.StandingAgentID || ad.Child.StandingAgentID != accepted.StandingAgentID ||
		ad.Child.StandingAgentID != id.StandingAgentID || ad.Upstream == nil ||
		ad.Upstream.RunID != run.RunID || ad.Upstream.TaskID != task.ID || ad.Upstream.AttemptID != attempt.ID {
		return out, invalid("worker_child_scope", "The accepted child identity is outside the current DAG attempt.")
	}
	return seam.DAGWorkerTarget{
		RunID: run.RunID, TaskID: task.ID, AttemptID: attempt.ID,
		WorkOriginID: w.WorkOriginID, InvocationID: invocation.InvocationID, OperationID: id.OperationID,
		PrincipalID: seam.OpaqueID(run.Principal), StandingAgentID: ad.Child.StandingAgentID,
		ConfigRevision: acceptedRevision, Child: seam.ConversationCoordinate{ConversationID: accepted.ConversationID,
			StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration},
	}, nil
}

// Existing private entry point delegates to the conversation chain authority.
func validateWorkerContinuationChain(ctx context.Context, store *conversationstore.Store, producer seam.WorkProducerIdentity, origin seam.OpaqueID, through int64, operation string, current seam.WorkDispatchCommand) error {
	qualified, err := store.ReadQualifiedWorkInvocationTx(ctx, nil, producer, origin, seam.OpaqueID(operation))
	if err != nil {
		return err
	}
	inv := qualified.Invocation
	if int64(inv.Sequence) != through || inv.Command.WorkOriginID != current.WorkOriginID || inv.Command.CommandID != current.CommandID || inv.Command.Target != current.Target {
		return invalid("worker_continuation_operation", "The accepted work command differs from its recorded continuation.")
	}
	return nil
}

func sameWorkerOrigin(a, b seam.AcceptedOrigin) bool {
	if a.Kind != b.Kind || a.AttachmentID != b.AttachmentID || a.AttachmentRevision != b.AttachmentRevision || a.ConversationID != b.ConversationID || a.Work == nil || b.Work == nil {
		return false
	}
	return a.Work.WorkOriginID == b.Work.WorkOriginID && a.Work.OriginOperationID == b.Work.OriginOperationID && a.Work.InvocationID == b.Work.InvocationID && a.Work.Producer == b.Work.Producer
}
