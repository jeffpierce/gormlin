package message

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) StopRecovery(ctx context.Context, request seam.RecoveryStopRequest) (seam.RecoveryStopReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	reply := seam.RecoveryStopReply{CommandID: request.CommandID, ConversationID: request.ConversationID, Outcome: "held", Attempt: seam.RecoveryAttemptView{AttemptOperationID: request.AttemptOperationID}}
	if request.CommandID == "" || request.AttemptOperationID == "" {
		return reply, fmt.Errorf("stop action identity incomplete")
	}
	store, ok := a.store.(seam.RecoveryStopStore)
	if !ok {
		return reply, fmt.Errorf("stop store unavailable")
	}
	prior, err := store.LoadRecoveryStop(ctx, request.CommandID)
	if err != nil {
		return reply, err
	}
	if prior != nil {
		if prior.Reply != nil && prior.Reply.Outcome != "held" {
			return *prior.Reply, nil
		}
	}
	if !a.reserveRecovery(request.ConversationID) {
		if stopRunning(request.AttemptOperationID) {
			// A second stop of the same attempt while the first is running is a
			// success, not an error: the first one is already doing the work.
			reply.Outcome = "already_stopping"
			a.log.Info("message: stop already running", "module", "message", "decision_point", "recovery_stop", "command_id", request.CommandID,
				"source_operation_id", request.AttemptOperationID, "conversation_id", request.ConversationID, "disposition", "already_stopping",
				"effect", "the earlier stop of this attempt is still running; this request ends here and succeeds")
			return reply, nil
		}
		reply.Error = recoveryFailure("conversation_operation_active", "This conversation has an active operation or recovery action.")
		return reply, nil
	}
	defer a.releaseRecovery(request.ConversationID)
	defer markStopRunning(request.AttemptOperationID)()
	c, attempt, handle, inspector, failure := a.stopContext(ctx, request)
	// Stop acts on the conversation as it is now; the page supplied no head to compare.
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	request.HeadID, request.Generation = c.HeadID, c.Generation
	if failure != nil {
		reply.Error = failure
		return reply, nil
	}
	classifier, ok := a.classifier.(seam.RecoveryStopClassifier)
	if !ok {
		return reply, fmt.Errorf("stop classifier unavailable")
	}
	viewClassifier, ok := a.classifier.(seam.RecoveryClassifier)
	if !ok {
		return reply, fmt.Errorf("recovery classifier unavailable")
	}
	observation := inspector.Inspect(ctx, attempt, handle)
	evidence := seam.RecoveryEvidence{Attempt: attempt, Conversation: c, Credential: handle, Observation: observation}
	reply.Attempt = viewClassifier.ClassifyRecovery(ctx, evidence)
	if failure := classifier.ClassifyRecoveryStop(ctx, evidence); failure != nil {
		if prior != nil {
			reply.StopOperationID = prior.OperationID
			return a.finishStop(ctx, store, *prior, evidence, seam.ProviderStopResult{Observation: observation, Reason: reply.Attempt.ReasonCode}, reply)
		}
		reply.Error = failure
		return reply, nil
	}
	intent := seam.RecoveryStopIntent{Request: request, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), CreatedAt: time.Now().UTC(), Session: attempt.Session, CredentialSource: attempt.Decision.CredentialSource}
	if prior == nil {
		intent, err = store.BeginRecoveryStop(ctx, intent)
		if err != nil {
			return reply, err
		}
	} else {
		intent = *prior
	}
	reply.StopOperationID = intent.OperationID
	a.log.Info("message: retained stop intent", "module", "message", "operation_id", intent.OperationID, "trace_id", intent.TraceID, "source_operation_id", attempt.OperationID, "command_id", request.CommandID, "thread_id", intent.Session.ProviderSessionID, "turn_id", intent.Session.ProviderTurnID, "interrupt_resent", intent.InterruptReserved)
	result := inspector.(seam.ProviderRecoveryStopper).StopRetained(ctx, attempt, handle, true, func(effectCtx context.Context) error {
		if err := store.ReserveRecoveryInterrupt(effectCtx, request.CommandID); err != nil {
			return err
		}
		a.log.Info("message: retained interrupt reserved", "module", "message", "operation_id", intent.OperationID, "trace_id", intent.TraceID, "source_operation_id", attempt.OperationID, "command_id", request.CommandID, "thread_id", intent.Session.ProviderSessionID, "turn_id", intent.Session.ProviderTurnID)
		return nil
	})
	return a.finishStop(ctx, store, intent, evidence, result, reply)
}

func (a *Authority) finishStop(ctx context.Context, store seam.RecoveryStopStore, intent seam.RecoveryStopIntent, evidence seam.RecoveryEvidence, result seam.ProviderStopResult, reply seam.RecoveryStopReply) (seam.RecoveryStopReply, error) {
	// Preserve a terminal observation even when the bounded remote wait expired.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	evidence.Observation = result.Observation
	reply.Attempt = a.classifier.(seam.RecoveryClassifier).ClassifyRecovery(persistCtx, evidence)
	terminalQualified := reply.Attempt.Qualified
	recoveryStore, err := a.recoveryStore()
	if err != nil {
		return reply, err
	}
	// Another host may have committed the original turn while this connection
	// waited. Return current local coordinates and remove resolved actions.
	durable, err := seam.ReadConversationIdentity(persistCtx, a.store, intent.Request.ConversationID)
	if err != nil {
		return reply, err
	}
	evidence.Conversation = durable
	reply.HeadID, reply.Generation = durable.HeadID, durable.Generation
	attempts, err := recoveryStore.LoadRecoveryAttempts(persistCtx, intent.Request.ConversationID, intent.Request.AttemptOperationID)
	if err != nil {
		return reply, err
	}
	if len(attempts) == 1 {
		evidence.Attempt = attempts[0]
		reply.Attempt = a.classifier.(seam.RecoveryClassifier).ClassifyRecovery(persistCtx, evidence)
	}
	reply.Attempt.ObservationID, reply.Attempt.ObservedAt = seam.NewOpaqueID(), time.Now().UTC()
	reply.InterruptRequested, reply.InterruptAcknowledged, reply.TerminalNotification = result.InterruptRequested, result.InterruptAcknowledged, result.TerminalNotification
	if intent.Reply != nil {
		reply.InterruptRequested = reply.InterruptRequested || intent.Reply.InterruptRequested
		reply.InterruptAcknowledged = reply.InterruptAcknowledged || intent.Reply.InterruptAcknowledged
		reply.TerminalNotification = reply.TerminalNotification || intent.Reply.TerminalNotification
	}
	if terminalQualified {
		reply.Outcome = "terminal_observed"
		if reply.TerminalNotification && reply.InterruptRequested && result.Observation.State == "interrupted" {
			reply.Outcome = "stopped"
		}
	} else {
		reason := result.Reason
		if reason == "" {
			reason = reply.Attempt.ReasonCode
		}
		reply.Attempt.ReasonCode = reason
		reply.Attempt.Message = stopHoldMessage(reason)
		reply.Error = recoveryFailure(reason, reply.Attempt.Message)
	}
	if err := recoveryStore.SaveRecoveryObservation(persistCtx, evidence.Conversation, intent.Request.AttemptOperationID, result.Observation, reply.Attempt); err != nil {
		return reply, err
	}
	return store.FinishRecoveryStop(persistCtx, intent, result.Observation, reply)
}

// recoveryStopsRunning holds the attempts a stop is working on right now.
var recoveryStopsRunning sync.Map

func stopRunning(attempt seam.OpaqueID) bool {
	_, running := recoveryStopsRunning.Load(attempt)
	return running
}

// markStopRunning records the attempt as being stopped; the returned func clears it.
func markStopRunning(attempt seam.OpaqueID) func() {
	recoveryStopsRunning.Store(attempt, struct{}{})
	return func() { recoveryStopsRunning.Delete(attempt) }
}

func stopHoldMessage(reason string) string {
	switch reason {
	case "terminal_evidence_missing":
		return "Provider history reports a terminal status without a completion timestamp. The original owner may still be running; no stop or safe continuation is confirmed."
	case "remote_owner_not_controllable":
		return "This connection cannot control the original active provider owner. The turn is not confirmed stopped; its request and recovery evidence remain retained."
	case "stop_rejoin_unavailable":
		return "The saved provider turn could not be rejoined and qualified. No stop is confirmed; check provider state again."
	case "attempt_already_resolved":
		return "The original operation finished locally while recovery was running. Refresh the saved conversation."
	default:
		return "The provider stop is not confirmed. The attempt is kept; press Stop again to send the interrupt again."
	}
}
