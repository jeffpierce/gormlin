package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (a *Authority) InspectRecovery(ctx context.Context, request seam.RecoveryInspectRequest) (seam.RecoveryInspectReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reply := seam.RecoveryInspectReply{ConversationID: request.ConversationID, Attempts: []seam.RecoveryAttemptView{}}
	store, err := a.recoveryStore()
	if err != nil {
		return reply, err
	}
	durable, err := seam.ReadConversationIdentity(ctx, a.store, request.ConversationID)
	if err != nil {
		return reply, err
	}
	c := durable
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	attempts, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, request.AttemptOperationID)
	if err != nil {
		return reply, err
	}
	for _, attempt := range attempts {
		active, err := a.IsOperationActive(ctx, attempt.OperationID)
		if err != nil {
			return reply, err
		}
		// Pending is the normal durable state before and during provider work.
		// The exact live owner already supplies progress and cancellation; it
		// is not an unresolved recovery attempt, even when its remote turn ID
		// has not arrived yet. Other attempts in this conversation remain visible.
		if active {
			a.log.Debug("message: recovery candidate still owned", "module", "message",
				"operation_id", attempt.OperationID, "conversation_id", c.ConversationID)
			continue
		}
		if attempt.State == "pending" {
			// The owner may have committed and finalized after the first read.
			// Re-read that exact candidate rather than showing a stale pending
			// snapshot as unknown recovery after a successful normal completion.
			current, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, attempt.OperationID)
			if err != nil {
				return reply, err
			}
			if len(current) != 1 || current[0].State != "pending" {
				a.log.Debug("message: recovery candidate settled during read", "module", "message",
					"operation_id", attempt.OperationID, "conversation_id", c.ConversationID)
				continue
			}
			attempt = current[0]
		}
		_, view, err := a.observeRecovery(ctx, c, attempt, store)
		if err != nil {
			return reply, err
		}
		reply.Attempts = append(reply.Attempts, view)
	}
	return reply, nil
}

func (a *Authority) ContinueRecovery(ctx context.Context, request seam.RecoveryContinueRequest) (seam.RecoveryContinueReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reply := seam.RecoveryContinueReply{CommandID: request.CommandID, ConversationID: request.ConversationID, Outcome: "held"}
	if request.CommandID == "" || request.AttemptOperationID == "" {
		return reply, recoveryRefusal(seam.CodeProtocolUnqualified, "recovery_action_identity", "This recovery action does not name the interrupted reply. Refresh and try again.")
	}
	store, err := a.recoveryStore()
	if err != nil {
		return reply, err
	}
	prior, err := store.LoadRecoveryAction(ctx, request)
	if err != nil {
		return reply, err
	}
	if prior != nil {
		return *prior, nil
	}
	if err := ctx.Err(); err != nil {
		return reply, err
	}
	durable, err := seam.ReadConversationIdentity(ctx, a.store, request.ConversationID)
	if err != nil {
		return reply, err
	}
	c := durable
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	if !a.reserveRecovery(request.ConversationID) {
		reply.Error = recoveryBusyFailure("This conversation is running another reply or recovery action. Try again when it finishes.")
		return reply, nil
	}
	defer a.releaseRecovery(request.ConversationID)
	// The page sends no head: Continue acts on the conversation as it is now.
	// The fresh inspection below is what proves the provider turn ended.
	request.HeadID, request.Generation = c.HeadID, c.Generation
	a.log.Info("message: recovery continue at current head", "module", "message", "decision_point", "recovery_continue",
		"command_id", request.CommandID, "operation_id", request.AttemptOperationID, "conversation_id", c.ConversationID,
		"head_id", c.HeadID, "generation", c.Generation)
	if a.recoveryBusy(c.ConversationID) {
		reply.Error = recoveryBusyFailure("This conversation is still running a reply. Try again when it finishes.")
		return reply, nil
	}
	attempts, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, request.AttemptOperationID)
	if err != nil {
		return reply, err
	}
	if len(attempts) != 1 {
		return reply, recoveryRefusal(seam.CodeConversationActionConflict, "recovery_attempt_missing", "This interrupted reply was already resolved. Refresh to see where the conversation stands.")
	}
	observation, view, err := a.observeRecovery(ctx, c, attempts[0], store)
	reply.Attempt = view
	if err != nil {
		return reply, err
	}
	if !view.Qualified {
		reply.Error = recoveryFailure(view.ReasonCode, view.Message)
		return reply, nil
	}
	reply, err = store.RetireProviderAttempt(ctx, request, observation, view)
	if err != nil {
		return reply, err
	}
	a.log.Info("message: recovery continued saved conversation", "module", "message", "operation_id", request.AttemptOperationID,
		"command_id", request.CommandID, "recovery_event_id", reply.RecoveryEventID, "conversation_head_id", reply.HeadID,
		"generation", reply.Generation, "remote_state", view.RemoteState, "next_native_context", "import_committed_history")
	return reply, nil
}
