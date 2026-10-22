package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"reflect"
	"sync"
	"time"
)

func (a *Authority) continuationControl(ctx context.Context, job *dispatchJob, history seam.Transcript, handle seam.CredentialHandle, log *slog.Logger) (*seam.ContinuationControl, *seam.TypedError) {
	if job.binding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return nil, nil
	}
	classifier, ok := a.classifier.(seam.ContinuationClassifier)
	target := nativeCompactionTarget(job)
	unresolvedCompaction := false
	if a.nativeContextCheckpoints != nil && history.Continuation != nil && history.Continuation.Receipt != nil {
		checkpoint, err := a.nativeContextCheckpoints.LoadNativeContextCheckpoint(ctx, target, history.Continuation.Receipt.ReceiptID)
		if err != nil {
			return nil, recoveryFailure("native_context_checkpoint_unavailable", "The retained native compaction state could not be read: "+err.Error())
		}
		snapshot := *history.Continuation
		snapshot.NativeContextCheckpoint = checkpoint
		unresolved, err := a.nativeContextCheckpoints.LoadUnresolvedNativeContextCompaction(ctx, target, history.Continuation.Receipt.ReceiptID)
		if err != nil {
			return nil, recoveryFailure("native_compaction_intent_unavailable", "The retained native compaction intent could not be read: "+err.Error())
		}
		unresolvedCompaction = unresolved != nil
		history.Continuation = &snapshot
	}
	store, storeOK := a.store.(seam.ContinuationStore)
	if !ok || !storeOK {
		return nil, &seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseProvider, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention, Message: "native continuity authority is unavailable"}
	}
	currentBinding := policyCurrentBinding(job)
	currentRouteModel := policyCurrentRouteModel(job)
	evidence := seam.ContinuationEvidence{NativeCatalogRefresh: job.nativeRefresh, History: history, Binding: currentBinding, RouteModel: currentRouteModel,
		Credential: handle, NativeHome: job.provider.nativeHome, NativeCompactionUnresolved: unresolvedCompaction}
	decision, failure := classifier.DecideContinuation(ctx, evidence)
	if failure != nil {
		return nil, failure
	}
	if job.policyNativeDecision != nil {
		var pendingErr error
		decision, pendingErr = pendingPolicyNativeDecision(decision, *job.policyNativeDecision)
		if pendingErr != nil {
			return nil, recoveryFailure("policy_pending_native_source_changed", pendingErr.Error())
		}
	}
	if decision.NativeHome != job.provider.nativeHome {
		return nil, recoveryFailure("accepted_native_home_mismatch", "Continuation does not match the accepted native home.")
	}
	log.Info("message: native continuation selected", "mode", decision.Mode, "reason", decision.Reason, "source_head", decision.SourceHead, "source_receipt", decision.SourceReceipt, "history_count", len(history.Entries))
	evidence.Decision = &decision
	instructionState, legacyDefinitions, instructionFailure := a.nativeStandingInstructions(ctx, job, history, decision)
	if instructionFailure != nil {
		return nil, instructionFailure
	}
	log.Info("message: native standing-agent attribution qualified", "format", instructionState.Format, "legacy_definition_count", len(legacyDefinitions))
	control := &seam.ContinuationControl{}
	callbacks := &seam.NativeContextCompactionCallbacks{}
	var intentMu sync.Mutex
	var retainedIntent *seam.NativeContextCompactionIntent
	logCompactionState := func(state string, cause *seam.UnderlyingCause, checkpointID seam.OpaqueID, observedTurn, itemID string) {
		intentMu.Lock()
		var intent *seam.NativeContextCompactionIntent
		if retainedIntent != nil {
			copy := *retainedIntent
			intent = &copy
		}
		intentMu.Unlock()
		if intent == nil {
			return
		}
		fields := []any{"receipt", true, "operation_id", intent.Target.OperationID, "conversation_id", intent.Target.ConversationID,
			"source_receipt_id", intent.Decision.SourceReceipt, "source_thread_id", intent.Decision.Session.ProviderSessionID,
			"source_tip_turn_id", intent.Decision.Session.ProviderTurnID, "intent_working_revision", intent.Target.WorkingRevision,
			"reserved_checkpoint_id", intent.ReservedCheckpointID, "state", state}
		if checkpointID != "" {
			fields = append(fields, "checkpoint_id", checkpointID)
		}
		if observedTurn != "" {
			fields = append(fields, "observed_turn_id", observedTurn)
		}
		if itemID != "" {
			fields = append(fields, "compaction_item_id", itemID)
		}
		if cause != nil {
			fields = append(fields, "cause_source", cause.Source, "cause_type", cause.Type)
		}
		log.Info("message.native_compaction_lifecycle", fields...)
	}
	callbacks.BeforeIssue = func(issueCtx context.Context, qualified seam.ContinuationDecision) error {
		if issueCtx == nil || issueCtx.Err() != nil || qualified.Mode != seam.ContinuationResume || qualified.Session == nil {
			return fmt.Errorf("native compaction intent requires a live qualified resume")
		}
		intent := seam.NativeContextCompactionIntent{Target: target, Decision: qualified, ReservedCheckpointID: seam.NewOpaqueID(), CreatedAt: time.Now().UTC()}
		writeCtx, cancel := context.WithTimeout(issueCtx, 5*time.Second)
		defer cancel()
		if err := a.nativeContextCheckpoints.BeginNativeContextCompaction(writeCtx, intent); err != nil {
			return fmt.Errorf("retain native compaction intent before provider request: %w", err)
		}
		intentMu.Lock()
		retainedIntent = &intent
		intentMu.Unlock()
		logCompactionState(seam.NativeCompactionPending, nil, "", "", "")
		return nil
	}
	callbacks.Refused = func(_ context.Context, cause seam.UnderlyingCause) error {
		if err := a.resolveNativeCompactionOutcome(target, seam.NativeCompactionRefused, cause); err != nil {
			return err
		}
		logCompactionState(seam.NativeCompactionRefused, &cause, "", "", "")
		return nil
	}
	callbacks.Unknown = func(_ context.Context, cause seam.UnderlyingCause) error {
		if err := a.resolveNativeCompactionOutcome(target, seam.NativeCompactionUnknown, cause); err != nil {
			return err
		}
		logCompactionState(seam.NativeCompactionUnknown, &cause, "", "", "")
		return nil
	}
	callbacks.Confirmed = func(_ context.Context, qualified seam.ContinuationDecision, observation seam.NativeContextCompactionObservation) error {
		intentMu.Lock()
		intent := retainedIntent
		intentMu.Unlock()
		if intent == nil || !reflect.DeepEqual(intent.Decision, qualified) {
			return fmt.Errorf("native compaction confirmation does not match its retained intent")
		}
		writeCtx, cancel := detachedCompactionWriteContext()
		defer cancel()
		checkpoint, err := a.nativeContextCheckpoints.ConfirmNativeContextCompaction(writeCtx, target, qualified, observation)
		if err != nil {
			return fmt.Errorf("provider compaction was observed but its checkpoint and intent were not retained: %w", err)
		}
		if checkpoint == nil {
			return fmt.Errorf("provider compaction confirmation returned no retained checkpoint")
		}
		control.Decision = qualified
		control.Decision.NativeContextCheckpointID = checkpoint.ID
		control.Decision.Session = &checkpoint.Observation.Session
		logCompactionState(seam.NativeCompactionConfirmed, nil, checkpoint.ID,
			checkpoint.Observation.Session.ProviderTurnID, checkpoint.Observation.ItemID)
		return nil
	}
	if a.nativeContextCheckpoints == nil {
		callbacks = nil
	}
	*control = seam.ContinuationControl{
		StandingInstructions: instructionState,
		LegacyDefinitions:    legacyDefinitions,
		Decision:             decision,
		NativeCompaction:     callbacks,
		Authorize: func(ctx context.Context, remote seam.RemoteContinuation) (seam.ContinuationDecision, *seam.TypedError) {
			ev := evidence
			ev.Remote = &remote
			effective, failure := classifier.DecideContinuation(ctx, ev)
			if failure == nil {
				control.Decision = effective
			}
			var completedAt any
			if remote.TurnCompletedAt != nil {
				completedAt = *remote.TurnCompletedAt
			}
			log.Info("message: native continuation observation", "thread_id", remote.ThreadID, "turn_id", remote.TurnID, "turn_status", remote.TurnStatus, "completed_at", completedAt, "thread_status", remote.ThreadStatus, "history_mode", remote.HistoryMode, "tip_method", remote.TipMethod, "complete", remote.Complete, "failure", remote.Failure, "decision_mode", effective.Mode, "decision_reason", effective.Reason, "accepted", failure == nil)
			return effective, failure
		},
		BeforeTurn: func(ctx context.Context, effective seam.ContinuationDecision, session seam.ProviderSession) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			effective.NativeHome = job.provider.nativeHome
			effective.Session = &session
			if err := store.BeginProviderAttempt(ctx, seam.ProviderAttempt{OperationID: job.op.operationID, Command: job.cmd, Decision: effective, Session: session, Authority: seam.AttemptAuthority{AgentDefinition: acceptedStandingAgent(job.agentDefinition), NativeHome: job.provider.nativeHome, OperationID: job.op.operationID, TraceID: job.op.traceID, ReceiptID: job.receiptID, AcceptedAt: job.acceptedAt, Binding: currentBinding, RouteModel: currentRouteModel, CredentialReferenceID: handle.ReferenceID(), CredentialGeneration: handle.Generation()}}); err != nil {
				return fmt.Errorf("persist native attempt before turn: %w", err)
			}
			log.Info("message: native attempt durable", "thread_id", session.ProviderSessionID)
			return nil
		},
		ObserveTurn: func(ctx context.Context, session seam.ProviderSession) error {
			if err := store.ObserveProviderTurn(ctx, job.op.operationID, session); err != nil {
				return err
			}
			log.Info("message: native turn durable", "thread_id", session.ProviderSessionID, "turn_id", session.ProviderTurnID)
			return nil
		},
	}
	return control, nil
}

func nativeCompactionTarget(job *dispatchJob) seam.ContextCheckpointTarget {
	target := seam.ContextCheckpointTarget{ConversationID: job.cmd.ConversationID, HeadID: job.cmd.ConversationHeadID,
		Generation: job.cmd.ExpectedConversationGeneration, OperationID: job.op.operationID}
	if job.working != nil {
		target.WorkingRevision = job.working.Revision
	}
	return target
}

func (a *Authority) resolveNativeCompactionOutcome(target seam.ContextCheckpointTarget, state string, cause seam.UnderlyingCause) error {
	ctx, cancel := detachedCompactionWriteContext()
	defer cancel()
	return a.nativeContextCheckpoints.ResolveNativeContextCompaction(ctx, target, state, &cause)
}

func detachedCompactionWriteContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func receiptResumption(d *seam.ContinuationDecision) seam.Resumption {
	if d == nil {
		return seam.Resumption{Status: string(seam.ResumptionNone), Decision: string(seam.ResumptionNone)}
	}
	return seam.Resumption{Status: d.Mode, Decision: d.Mode, SourceGeneration: &d.SourceGeneration}
}
