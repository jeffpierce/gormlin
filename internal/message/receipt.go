package message

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// commitCompleted is lifecycle step 7 for the completed path: commit the
// result and receipt as one unit through seam.MessageStore.CommitCompleted. A
// commit conflict does not invent a completed outcome; it demotes to failed
// with CodeCommitConflict and falls back to RecordReceipt so the provider
// evidence is retained without advancing the local head
// (identity-coordinates.v1.md:49-52, operation-envelope.v1.md's causal
// relationships section).
func (a *Authority) commitCompleted(job *dispatchJob, actual seam.BindingCoordinate, handle seam.CredentialHandle,
	outcome seam.DispatchOutcome, timing seam.Timing, lastSeq *int64, streamID seam.OpaqueID,
	response *seam.Content, log *slog.Logger) {

	actualBinding := policyActualBinding(job, &actual)
	if actualBinding == nil {
		actualBinding = &actual
	}
	cmd := job.cmd
	env := envelopeFor(job.op.configRevision, job.op, cmd, seam.SchemaResult)
	result := seam.Result{
		WorkingTurns:         job.working,
		SentKeyframe:         job.sentHarnessKeyframe(),
		HostPromptAppends:    job.sentHarnessAppends(),
		FinalAssistantReport: completedAssistantReport(job, outcome),
		Envelope:             env,
		StandingAgentID:      cmd.StandingAgentID,
		ConversationID:       cmd.ConversationID,
		MessageID:            cmd.MessageID,
		MessageGeneration:    cmd.MessageGeneration,
		Outcome:              seam.OutcomeCompleted,
		// Response is the ONE assistant row for this operation generation:
		// dispatch.go assembles it from the sink's coalesced text runs
		// interleaved with the tool loop's tool_call/tool_result parts (D2:
		// one assistant row per generation, no schema change). Nil only when
		// the stream carried no assistant content at all.
		Response:               response,
		ConversationHeadID:     cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration,
		ActualBinding:          actualBinding,
		ActualRouteModel:       policyActualRouteModel(job, actualBinding),
		RequestSettings:        seam.CloneModelRequestSettings(job.op.requestSettings),
		DeferredTools:          job.deferredToolsTurn(),
		StreamID:               streamID,
		LastSequence:           lastSeq,
		ReceiptID:              job.receiptID,
	}
	receipt := a.buildReceipt(job, actualBinding, handle, seam.OutcomeCompleted, outcome, nil, timing)

	commit, err := a.store.CommitCompleted(context.Background(), result, receipt, cmd.Input)
	if err != nil {
		log.Warn("message: commit conflict", "decision_point", "commit", "err", err, "receipt", true)
		typedErr := seam.TypedError{
			Code: seam.CodeCommitConflict, Phase: seam.PhaseCommit,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
			Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationTransient,
			Message:         "local conversation head commit lost a generation race",
			UnderlyingCause: seam.UnderlyingCause{Source: "seam.MessageStore", Type: "commit_conflict", Message: err.Error()},
		}
		result.Outcome = seam.OutcomeFailed
		result.Error = &typedErr
		result.ConversationHeadID = cmd.ConversationHeadID
		result.ConversationGeneration = cmd.ExpectedConversationGeneration
		receipt.Outcome = seam.OutcomeFailed
		receipt.Error = &typedErr
		if recErr := a.recordTerminal(receipt, result); recErr != nil {
			log.Error("message: receipt retention failed after commit conflict", "err", recErr, "receipt", true)
		}
		a.emitResultAndError(job, result, &typedErr, log)
		a.finalize(job, seam.OutcomeFailed, typedErr.Code)
		return
	}

	result.ConversationHeadID = commit.HeadID
	result.ConversationGeneration = commit.Generation
	logCommittedResult(log, result)
	a.emitResultAndError(job, result, nil, log)
	a.finalize(job, seam.OutcomeCompleted, "")
}

// recordNonCompleted is lifecycle step 7 for every outcome that is not
// completed: failed, cancelled, held, or uncertain. It always records a
// receipt (never commits a head) and always emits the result plus the error
// event.
func (a *Authority) recordNonCompleted(job *dispatchJob, actualBinding *seam.BindingCoordinate, handle seam.CredentialHandle,
	outcome seam.DispatchOutcome, typedErr seam.TypedError, timing seam.Timing, lastSeq *int64, streamID seam.OpaqueID, log *slog.Logger) {

	actualBinding = policyActualBinding(job, actualBinding)
	cmd := job.cmd
	env := envelopeFor(job.op.configRevision, job.op, cmd, seam.SchemaResult)
	wireOutcome := wireOutcomeFor(typedErr.Code)
	result := seam.Result{
		WorkingTurns:           job.working,
		SentKeyframe:           job.sentHarnessKeyframe(),
		HostPromptAppends:      job.sentHarnessAppends(),
		Envelope:               env,
		StandingAgentID:        cmd.StandingAgentID,
		ConversationID:         cmd.ConversationID,
		MessageID:              cmd.MessageID,
		MessageGeneration:      cmd.MessageGeneration,
		Outcome:                wireOutcome,
		ConversationHeadID:     cmd.ConversationHeadID,
		ConversationGeneration: cmd.ExpectedConversationGeneration,
		ActualBinding:          actualBinding,
		ActualRouteModel:       policyActualRouteModel(job, actualBinding),
		RequestSettings:        seam.CloneModelRequestSettings(job.op.requestSettings),
		DeferredTools:          job.deferredToolsTurn(),
		StreamID:               streamID,
		LastSequence:           lastSeq,
		ReceiptID:              job.receiptID,
		Error:                  &typedErr,
	}
	receipt := a.buildReceipt(job, actualBinding, handle, wireOutcome, outcome, &typedErr, timing)

	// Started describes the last provider boundary. A refused later request
	// does not undo work produced by earlier rounds of this same operation.
	if job.possibleProviderEffect {
		partial := retainedPartial(job.partialContent, job.partialToolCalls, typedErr)
		result.Response = &partial
		result.PartialCommitted = true
		commit, err := a.store.CommitPartial(context.Background(), result, receipt, cmd.Input)
		if err == nil {
			result.ConversationHeadID = commit.HeadID
			result.ConversationGeneration = commit.Generation
			log.Info("message: partial committed", "decision_point", "commit", "outcome", wireOutcome,
				"head_generation", commit.Generation, "partial_committed", true, "receipt", true)
			a.emitResultAndError(job, result, &typedErr, log)
			a.finalize(job, wireOutcome, typedErr.Code)
			return
		}
		log.Error("message: partial commit failed", "effect", "partial work could not be saved to the conversation transcript", "decision_point", "commit",
			"cause_type", typedCauseType(err), "cause", err.Error(), "outcome", wireOutcome, "partial_committed", false)
		result.PartialCommitted = false
		result.ConversationHeadID = cmd.ConversationHeadID
		result.ConversationGeneration = cmd.ExpectedConversationGeneration
		typedErr.UnderlyingCause.CauseChain = append(typedErr.UnderlyingCause.CauseChain, "partial_commit_failed: "+typedCauseType(err))
		typedErr.Message += " Partial work could not be saved locally."
		result.Error = &typedErr
		receipt.Error = &typedErr
	}

	if err := a.recordTerminal(receipt, result); err != nil {
		log.Error("message: receipt recording failed", "err", err, "receipt", true)
	} else {
		log.Info("message: receipt recorded", "decision_point", "commit", "outcome", wireOutcome,
			"error_code", typedErr.Code, "error_phase", typedErr.Phase,
			"cause_source", typedErr.UnderlyingCause.Source,
			"cause_type", typedErr.UnderlyingCause.Type, "cause_reason", typedErr.UnderlyingCause.Reason, "receipt", true)
	}
	a.emitResultAndError(job, result, &typedErr, log)
	a.finalize(job, wireOutcome, typedErr.Code)
}

// buildReceipt fills every gormlin.message.receipt.v1 field, explicit null or
// unknown where the F01 phase genuinely has nothing to report.
func (a *Authority) buildReceipt(job *dispatchJob, actualBinding *seam.BindingCoordinate, handle seam.CredentialHandle,
	outcome seam.Outcome, dispatchOutcome seam.DispatchOutcome, typedErr *seam.TypedError, timing seam.Timing) seam.Receipt {

	actualBinding = policyActualBinding(job, actualBinding)
	cmd := job.cmd
	env := envelopeFor(job.op.configRevision, job.op, cmd, seam.SchemaReceipt)

	var routeGen *int
	var credRef *seam.CredentialReferenceID
	var credGen *int64
	if actualBinding != nil {
		g := actualBinding.RouteGeneration
		routeGen = &g
	}
	if handle != nil {
		ref := handle.ReferenceID()
		credRef = &ref
		gen := handle.Generation()
		credGen = &gen
	}
	if actualBinding != nil && job.policyLastEffect != nil {
		ref, generation := job.policyLastEffect.CredentialReferenceID, job.policyLastEffect.CredentialGeneration
		credRef, credGen = &ref, &generation
	}

	evidence := make([]seam.Evidence, 0, len(dispatchOutcome.Evidence))
	for _, e := range dispatchOutcome.Evidence {
		e.RedactionStatus = "redacted"
		evidence = append(evidence, e)
	}

	return seam.Receipt{
		NativeHome:            job.provider.nativeHome,
		Envelope:              env,
		ReceiptID:             job.receiptID,
		CommandID:             cmd.CommandID,
		Outcome:               outcome,
		AgentDefinition:       acceptedStandingAgent(job.agentDefinition),
		NativeCatalogRefresh:  job.nativeRefresh,
		IntendedBinding:       job.binding,
		IntendedRouteModel:    seam.CloneRouteModelCoordinate(job.routeModel),
		ActualBinding:         actualBinding,
		ActualRouteModel:      policyActualRouteModel(job, actualBinding),
		RequestSettings:       seam.CloneModelRequestSettings(job.op.requestSettings),
		RequestAdjustments:    seam.CloneRequestAdjustments(dispatchOutcome.RequestAdjustments),
		RouteGeneration:       routeGen,
		CredentialReferenceID: credRef,
		CredentialGeneration:  credGen,
		ProviderSession:       dispatchOutcome.ProviderSession,
		Continuation:          dispatchOutcome.Continuation,
		Usage:                 dispatchOutcome.Usage,
		UsageAttemptIDs:       append([]seam.OpaqueID(nil), job.usageAttemptIDs...),
		Billing:               a.receiptBilling(job),
		Fallback:              seam.Fallback{Decision: string(seam.FallbackNotApplicable)},
		Resumption:            receiptResumption(dispatchOutcome.Continuation),
		Timing:                timing,
		Evidence:              evidence,
		Error:                 typedErr,
	}
}

// emitResultAndError sends gormlin.message.result.v1 always, and
// gormlin.message.error.v1 whenever the result is not completed.
func (a *Authority) emitResultAndError(job *dispatchJob, result seam.Result, typedErr *seam.TypedError, log *slog.Logger) {
	if err := job.sink.Result(result); err != nil {
		log.Error("message: emit result failed", "err", err)
	}
	if typedErr == nil {
		return
	}
	env := envelopeFor(job.op.configRevision, job.op, job.cmd, seam.SchemaErrorEvent)
	errEvent := seam.ErrorEvent{Envelope: env, MessageID: job.cmd.MessageID, MessageGeneration: job.cmd.MessageGeneration, Error: *typedErr}
	if err := job.sink.Error(errEvent); err != nil {
		log.Error("message: emit error event failed", "err", err)
	}
}

// finalize retires the operation from host-owned state: it leaves inFlight,
// becomes the last-observed operation, and its outcome is counted. This is
// the only place terminal bookkeeping happens, so Diagnostic never
// double-counts or reads a half-updated operation.
func (a *Authority) finalize(job *dispatchJob, outcome seam.Outcome, errCode seam.Code) {
	op := job.op
	if err := a.finishInboxDispatch(context.Background(), job, false, string(errCode)); err != nil {
		a.log.Error("message: inbox terminal retention failed", "module", "message", "operation_id", op.operationID, "cause", typedCauseType(err))
	}
	now := time.Now().UTC()
	a.mu.Lock()
	delete(a.inFlight, op.operationID)
	a.counts[outcome]++
	summary := &seam.OperationSummary{
		OperationID: op.operationID, TraceID: op.traceID, CommandID: op.commandID,
		Binding: &op.binding, Outcome: outcome, TerminalAt: &now, ErrorCode: errCode,
	}
	a.lastObserved = summary
	a.mu.Unlock()
	retireOrdinaryInvocation(a, op.operationID, outcome)
	a.finishControlledContext(op)
	if goal := a.terminalGoalExecution(op); goal != nil && goal.WorkRole == "primary" && a.onGoalTerminal != nil {
		if err := a.onGoalTerminal(context.Background(), *goal, job.cmd, job.binding, seam.WorkBindingIntent{}, seam.CloneRouteModelCoordinate(job.routeModel), outcome, errCode, job.receiptID); err != nil {
			a.logWith(op.operationID, op.traceID).Warn("message: goal terminal observation failed", "effect", "goal continuation is not advanced for this operation", "decision_point", "goal_continuation", "outcome", outcome, "cause_type", typedCauseType(err))
		}
	}

	if a.onTerminal != nil {
		a.onTerminal(op.operationID)
	}
	a.scheduleInbox(op.conversationID)
}

// envelopeFor builds the shared envelope fields every record derived from one
// operation carries. Each caller sets its own SchemaVersion.
func envelopeFor(cfgRev seam.ConfigRevision, op *opState, cmd seam.SendCommand, schema string) seam.Envelope {
	return seam.Envelope{
		SchemaVersion:  schema,
		OperationID:    op.operationID,
		TraceID:        op.traceID,
		CreatedAt:      time.Now().UTC(),
		ConfigRevision: cfgRev,
		Actor:          seam.ActorStandingAgent,
		Redaction:      seam.StandardRedaction(),
		Causal: seam.Causal{
			CausalID:           seam.NewOpaqueID(),
			ParentOperationID:  workParentOperation(cmd),
			CommandID:          op.commandID,
			ConversationID:     cmd.ConversationID,
			ConversationHeadID: cmd.ConversationHeadID,
			MessageID:          cmd.MessageID,
			MessageGeneration:  cmd.MessageGeneration,
			EmittedBy:          string(seam.ModuleMessage),
		},
	}
}
