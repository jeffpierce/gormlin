package message

import (
	"context"
	"fmt"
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
	transcript, err := a.store.LoadTranscript(ctx, request.ConversationID)
	if err != nil {
		return reply, err
	}
	c := transcript.Conversation
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	if !recoveryHeadMatches(c, request.ExpectedHeadID, request.ExpectedGeneration) {
		reply.Error = recoveryFailure("recovery_head_stale", "Saved conversation changed; refresh before inspecting recovery.")
		return reply, nil
	}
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
	if request.CommandID == "" || request.AttemptOperationID == "" || request.ObservationID == "" {
		return reply, fmt.Errorf("recovery action identity is incomplete")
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
		if prior.ConversationID != request.ConversationID || prior.Attempt.AttemptOperationID != request.AttemptOperationID {
			return reply, fmt.Errorf("recovery action command identity was reused")
		}
		return *prior, nil
	}
	if err := ctx.Err(); err != nil {
		return reply, err
	}
	if !a.reserveRecovery(request.ConversationID) {
		reply.HeadID, reply.Generation = request.ExpectedHeadID, request.ExpectedGeneration
		reply.Error = recoveryFailure("conversation_operation_active", "This conversation has an active operation or recovery action; try again after it finishes.")
		return reply, nil
	}
	defer a.releaseRecovery(request.ConversationID)
	transcript, err := a.store.LoadTranscript(ctx, request.ConversationID)
	if err != nil {
		return reply, err
	}
	c := transcript.Conversation
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	if !recoveryHeadMatches(c, request.ExpectedHeadID, request.ExpectedGeneration) {
		reply.Error = recoveryFailure("recovery_head_stale", "Saved conversation changed; refresh the recovery state.")
		return reply, nil
	}
	if a.recoveryBusy(c.ConversationID) {
		reply.Error = recoveryFailure("conversation_operation_active", "A conversation operation is still active; recovery remains held.")
		return reply, nil
	}
	attempts, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, request.AttemptOperationID)
	if err != nil {
		return reply, err
	}
	if len(attempts) != 1 {
		return reply, fmt.Errorf("recovery attempt was not found in this conversation")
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
