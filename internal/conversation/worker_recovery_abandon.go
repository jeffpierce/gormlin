package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AbandonNativeWorkerRecovery(ctx context.Context, inv seam.WorkerRecoveryInvocation) (seam.WorkerRecoveryReply, error) {
	var reply seam.WorkerRecoveryReply
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "abandon_native" || r.OperationID == "" || r.ExpectedHeadID == "" || r.ExpectedGeneration == nil || r.ObservationID == "" || r.AcknowledgeUncertainty == nil {
		return reply, recoveryAuthError("worker_recovery_abandon_request", "The native abandonment request is incomplete or invalid.")
	}
	actorEndpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return reply, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	accepted, _, err := validateRecoverySourcePrincipal(ctx, tx, inv.Actor, r.OperationID)
	if err != nil {
		tx.Close()
		return reply, err
	}
	base := seam.OrphanReleaseReply{OperationID: r.OperationID, ConversationID: accepted.ConversationID, HeadID: r.ExpectedHeadID, Generation: *r.ExpectedGeneration}
	request, err := readNativeAbandonRequestTx(ctx, tx, string(r.ObservationID), base)
	tx.Close()
	if err != nil {
		return reply, err
	}
	if request.Endpoint != actorEndpoint {
		return reply, recoveryAuthError("worker_recovery_attachment_owner", "The saved native recovery attachment is owned by another live endpoint.")
	}
	request.Recovery = &inv
	cmd := seam.OrphanReleaseCommand{OrphanInspectRequest: request, CommandID: seam.WorkerRecoveryCommandID(inv), ObservationID: r.ObservationID, AcknowledgeUncertainty: *r.AcknowledgeUncertainty}
	released, err := s.AbandonNativeOrphan(ctx, cmd)
	if err != nil {
		return reply, err
	}
	return seam.WorkerRecoveryReply{Action: r.Action, Abandonment: &released}, nil
}

func (s *Store) QualifyWorkerRecoveryRetry(ctx context.Context, inv seam.WorkerRecoveryInvocation) (seam.DAGTaskCommand, error) {
	var command seam.DAGTaskCommand
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "retry_native" || r.OperationID == "" || r.RunID == "" || r.TaskID == "" || r.ExpectedAttemptID == "" || r.NativeAbandonReceiptID == "" || r.AcknowledgeUnknownOutcome == nil {
		return command, recoveryAuthError("worker_recovery_retry_request", "The native retry request is incomplete or invalid.")
	}
	endpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return command, err
	}
	if _, _, err = validateRecoverySourcePrincipalFromRequest(ctx, s, inv, r.OperationID); err != nil {
		return command, err
	}
	command = seam.DAGTaskCommand{CommandID: seam.WorkerRecoveryCommandID(inv), Action: "retry", RunID: r.RunID, TaskID: r.TaskID, ExpectedAttemptID: r.ExpectedAttemptID, NativeAbandonReceiptID: r.NativeAbandonReceiptID, ExpectedSourceOperationID: r.OperationID, AcknowledgeUnknownOutcome: *r.AcknowledgeUnknownOutcome, Endpoint: endpoint, Recovery: &inv}
	return command, nil
}

func validateRecoverySourcePrincipalFromRequest(ctx context.Context, s *Store, inv seam.WorkerRecoveryInvocation, source seam.OpaqueID) (seam.Accepted, seam.AcceptedOrigin, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.Accepted{}, seam.AcceptedOrigin{}, err
	}
	defer tx.Close()
	return validateRecoverySourcePrincipal(ctx, tx, inv.Actor, source)
}
