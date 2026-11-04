package message

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type admissionFunc func(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error)
type workDecisionFunc func(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error)

func (a *Authority) send(ctx context.Context, cmd seam.SendCommand, sink Sink, admit admissionFunc, decide workDecisionFunc) (seam.Accepted, error) {
	operationID := seam.NewOpaqueID()
	traceID := seam.NewOpaqueID()
	if !a.beginSend() {
		failure := runtimeAdmissionFailure("message_authority_closed")
		logSendAcceptance(a.logWith(operationID, traceID), cmd,
			seam.Accepted{Envelope: seam.Envelope{OperationID: operationID}, State: seam.AcceptanceRejected}, string(failure.Code))
		return seam.Accepted{}, failure
	}
	defer a.admissionWG.Done()
	now := time.Now().UTC()
	causalID := seam.NewOpaqueID()
	if cmd.Origin != nil && cmd.Origin.Work != nil {
		cmd.OperationID, cmd.TraceID = operationID, traceID
		cmd.Causal.CausalID = causalID
		cmd.Causal.ParentOperationID = workParentOperation(cmd)
	}
	log := a.logWith(operationID, traceID)
	revision := a.configRevision
	var revisionErr error
	settings := a.generalSettings
	var settingsErr error
	if a.readAdmissionConfig != nil {
		revision, settings, settingsErr = a.readAdmissionConfig(ctx)
	} else {
		revision, revisionErr = a.acceptanceRevision(ctx)
		if a.readGeneralSettings != nil {
			settings, settingsErr = a.readGeneralSettings(ctx)
		}
	}

	env := seam.Envelope{
		SchemaVersion:  seam.SchemaAccepted,
		OperationID:    operationID,
		TraceID:        traceID,
		CreatedAt:      now,
		ConfigRevision: revision,
		Actor:          seam.ActorStandingAgent,
		Redaction:      seam.StandardRedaction(),
		Causal: seam.Causal{
			CausalID:           causalID,
			ParentOperationID:  workParentOperation(cmd),
			CommandID:          cmd.CommandID,
			ConversationID:     cmd.ConversationID,
			ConversationHeadID: cmd.ConversationHeadID,
			MessageID:          cmd.MessageID,
			MessageGeneration:  cmd.MessageGeneration,
			EmittedBy:          string(seam.ModuleMessage),
		},
	}

	var binding seam.BindingCoordinate
	var provider providerSnapshot
	var routeModel *seam.RouteModelCoordinate
	var agentDefinition *seam.StandingAgentDefinition
	var typedErr *seam.TypedError
	var pooled *poolPick
	if cmd.RouteModel != nil && settingsErr == nil {
		var selected currentRouteSelection
		selected, pooled = a.selectRouteForSend(ctx, &cmd, revision, settings, operationID, traceID)
		binding, provider, routeModel, typedErr = selected.binding, selected.provider, selected.choice, selected.failure
		revision, settings, settingsErr = selected.revision, selected.settings, selected.settingsErr
		env.ConfigRevision = revision
		if typedErr == nil && revisionErr == nil && settingsErr == nil {
			agentDefinition, typedErr = a.resolveStandingAgent(ctx, revision, &cmd)
		}
	} else {
		if revisionErr == nil {
			agentDefinition, typedErr = a.resolveStandingAgent(ctx, revision, &cmd)
		}
		if typedErr == nil && cmd.RouteModel == nil {
			binding, provider, typedErr = a.selectProvider(ctx, revision, cmd)
		}
	}
	if typedErr == nil && routeModel == nil {
		typedErr = expectedBindingFailure(cmd.ExpectedBinding, binding, provider)
	}
	providerTransferred := false
	defer func() {
		if !providerTransferred {
			provider.release()
		}
	}()
	if err := admitImageInput(cmd, provider.adapter, binding, routeModel); err != nil && typedErr == nil {
		typed := imageInputFailure(err)
		typedErr = &typed
	}
	if revisionErr != nil {
		typed := policyUnavailable(revisionErr)
		typedErr = &typed
	}
	if settingsErr != nil && typedErr == nil {
		typed := policyUnavailable(settingsErr)
		typedErr = &typed
	}
	var requestSettings *seam.ModelRequestSettings
	if typedErr == nil {
		chatEffort := ""
		if cmd.Origin != nil {
			if choices, ok := a.store.(seam.ConversationModelChoiceStore); ok {
				var readErr error
				chatEffort, readErr = choices.ReadConversationEffortOverride(ctx, cmd.Origin.Endpoint, cmd.ConversationID)
				if readErr != nil {
					typed := policyUnavailable(readErr)
					typedErr = &typed
				}
			} else {
				typed := policyUnavailable(fmt.Errorf("conversation effort preference reader is unavailable"))
				typedErr = &typed
			}
		}
		if typedErr != nil {
			// Preserve the read failure; never send with a guessed lower tier.
		} else {
			var settingsErr error
			requestSettings, settingsErr = seam.CaptureAcceptedModelRequestSettingsPool(settings, agentDefinition, advertisedEffortFor(binding, routeModel), chatEffort, pooled.poolEffort())
			if settingsErr != nil {
				typed := modelRequestSettingsFailure(settingsErr)
				typedErr = &typed
			}
			if typedErr == nil {
				qualifyThinkingPreference(requestSettings, binding, routeModel)
				seam.ApplyAccountRequestPolicies(requestSettings, settings, binding.AccountID)
			}
		}
	}
	permissionTier, tierErr := seam.ResolvePermissionTier(settings.ConversationPermissionTiers[string(cmd.ConversationID)], "", settings.DefaultPermissionTier, revision)
	if tierErr != nil && typedErr == nil {
		typed := permissionTierFailure(tierErr)
		typedErr = &typed
	}
	workspaceSelection, workspaceErr := admittedWorkspace(ctx, settings, a.workspaceRoot, a.workspaceReader, cmd.ConversationID)
	settings.WorkspaceRoot = workspaceSelection.Path
	if workspaceErr != nil && typedErr == nil {
		typed := workspaceFailure(workspaceErr)
		typedErr = &typed
	}
	admitted, hostDefs, roleErr := a.admitRole(cmd.StandingAgentID, agentDefinition)
	if roleErr != nil && typedErr == nil {
		typedErr = roleErr
	}
	if typedErr != nil {
		log.Info("message: rejected at validation", "receipt", true, "reason", typedErr.Code, "decision_point", "route_selection",
			"cause_type", typedErr.UnderlyingCause.Type, "cause", typedErr.UnderlyingCause.Message,
			"conversation_id", cmd.ConversationID, "caller_head", cmd.ConversationHeadID,
			"caller_generation", cmd.ExpectedConversationGeneration)
		accepted := rejectedAccepted(env, cmd, *typedErr)
		if decide != nil {
			return a.recordWorkRefusal(ctx, cmd, accepted, *typedErr, sink, decide, log)
		}
		logSendAcceptance(log, cmd, accepted, string(typedErr.Code))
		if err := sink.Accepted(accepted); err != nil {
			return accepted, fmt.Errorf("message: emit rejected accepted: %w", err)
		}
		if err := sink.Error(errorEventFor(env, cmd, *typedErr)); err != nil {
			return accepted, fmt.Errorf("message: emit rejection error event: %w", err)
		}
		return accepted, nil
	}

	// Admission: append to the unbounded FIFO; this never waits on dispatch.
	// The durable command carries the SAME host-minted operation, trace and
	// selected settings revision as its acceptance for GUI and work ingress.
	cmd.Envelope = env
	cmd.SchemaVersion = seam.SchemaSendCommand
	receiptID := seam.NewOpaqueID()
	op := &opState{configRevision: revision, permissionTier: permissionTier, workspaceRoot: settings.WorkspaceRoot, workspaceSource: workspaceSelection.Source, workspaceRevision: workspaceSelection.Revision, standingAgentID: cmd.StandingAgentID, conversationID: cmd.ConversationID, operationID: operationID, traceID: traceID, commandID: cmd.CommandID, binding: binding, routeModel: routeModel, generalSettings: settings, acceptedAt: now}
	op.usageMetadata = provider.metadata
	sink = &firstEventLogSink{down: sink, log: log, op: op}
	op.requestSettings = seam.CloneModelRequestSettings(requestSettings)
	op.hostGate = make(chan struct{})
	op.hostCallsChanged = make(chan struct{})
	job := &dispatchJob{cmd: cmd, binding: binding, routeModel: routeModel, provider: provider, sink: sink, op: op, acceptedAt: now,
		receiptID: receiptID, ready: make(chan struct{}), agentDefinition: agentDefinition, hostDefinitions: hostDefs, admitted: admitted}
	job.toolLoad = a.newToolLoad(op, hostDefs)

	if !a.admitAgainstRecovery(op) {
		typed := conversationBusyError("conversation already has an active operation or recovery mutation")
		accepted := rejectedAccepted(env, cmd, typed)
		if decide != nil {
			return a.recordWorkRefusal(ctx, cmd, accepted, typed, sink, decide, log)
		}
		logSendAcceptance(log, cmd, accepted, string(typed.Code))
		if err := sink.Accepted(accepted); err != nil {
			return accepted, err
		}
		if err := sink.Error(errorEventFor(env, cmd, typed)); err != nil {
			return accepted, err
		}
		return accepted, nil
	}
	env.Causal.RouteInstanceID = ptr(binding.RouteInstanceID)
	env.Causal.RouteGeneration = intPtr(binding.RouteGeneration)
	input := cmd.Input
	accepted := seam.Accepted{
		InboxItems:                     cmd.InboxBatch,
		Envelope:                       env,
		Input:                          &input,
		CommandID:                      cmd.CommandID,
		StandingAgentID:                cmd.StandingAgentID,
		ConversationID:                 cmd.ConversationID,
		ConversationHeadID:             cmd.ConversationHeadID,
		ExpectedConversationGeneration: cmd.ExpectedConversationGeneration,
		MessageID:                      cmd.MessageID,
		MessageGeneration:              cmd.MessageGeneration,
		SelectedBinding:                binding,
		SelectedRouteModel:             seam.CloneRouteModelCoordinate(routeModel),
		RequestSettings:                seam.CloneModelRequestSettings(op.requestSettings),
		PermissionTier:                 permissionTier,
		ProviderSnapshot:               provider.acceptanceSnapshot(),
		Workspace:                      &workspaceSelection,
		AgentDefinition:                acceptedStandingAgent(agentDefinition),
		State:                          seam.AcceptanceAccepted,
		ReceiptID:                      receiptID,
		Provenance:                     acceptedProvenance(cmd),
	}
	accepted, existing, admissionErr := a.admitCurrentHead(ctx, job, accepted, admit, log)
	if admissionErr != nil {
		a.releaseUndispatched(op)
		typed := typedErrorFromJournal(admissionErr)
		rejected := rejectedAccepted(env, cmd, typed)
		if decide != nil {
			return a.recordWorkRefusal(ctx, cmd, rejected, typed, sink, decide, log)
		}
		logSendAcceptance(log, cmd, rejected, string(typed.Code))
		if emitErr := sink.Accepted(rejected); emitErr != nil {
			return rejected, fmt.Errorf("message: emit journal rejection accepted: %w", emitErr)
		}
		if emitErr := sink.Error(errorEventFor(env, cmd, typed)); emitErr != nil {
			return rejected, fmt.Errorf("message: emit journal rejection error: %w", emitErr)
		}
		return rejected, nil
	}
	if existing != nil {
		a.releaseUndispatched(op)
		logSendAcceptance(log, cmd, *existing, "same_command_replay")
		return *existing, nil
	}
	a.captureGoalExecution(ctx, job, log)
	job.policyAccepted = &accepted
	cmd, env = job.cmd, accepted.Envelope
	logAcceptedModelSettings(log, op)
	a.announcePool(ctx, job, pooled, log)
	if a.journal != nil {
		a.mu.Lock()
		op.journalAdmitted = true
		a.mu.Unlock()
	}
	if job.nativeRefresh != nil {
		log.Info("message: native tool refresh bound", "receipt", true, "refresh_command_id", job.nativeRefresh.CommandID, "refresh_receipt_id", job.nativeRefresh.ReceiptID, "source_session_id", job.nativeRefresh.SourceSessionID, "source_head", job.nativeRefresh.HeadID, "tool_catalog_digest", job.nativeRefresh.Snapshot.Tools.Digest, "tool_count", job.nativeRefresh.Snapshot.Tools.Count, "provider_effect", false)
	}
	a.logPalaceInstructions(job)
	if a.journal != nil {
		job.sink = newJournalSink(sink, a.journal, cmd, op)
	}
	a.mu.Lock()
	depth := a.queuedCount
	job.queuedAt = time.Now()
	a.cmdQueue = append(a.cmdQueue, job)
	a.queuedCount++
	providerTransferred = true
	select {
	case a.cmdWake <- struct{}{}:
	default:
	}
	a.mu.Unlock()
	defer close(job.ready)

	a.mu.Lock()
	a.lastObserved = &seam.OperationSummary{
		OperationID: operationID, TraceID: traceID, CommandID: cmd.CommandID,
		Binding: &binding, StartedAt: now,
	}
	a.mu.Unlock()

	log.Info("message: accepted", "model_binding_id", binding.ModelBindingID,
		"account_id", binding.AccountID, "route_instance_id", binding.RouteInstanceID,
		"vendor_model_id", binding.VendorModelID, "route_model_observation_id", routeModelObservationID(routeModel),
		"decision_point", "route_selection", "queue_depth", depth+1, "bound", 0,
		"config_revision", revision, "workspace_root", settings.WorkspaceRoot,
		"workspace_source", workspaceSelection.Source, "workspace_revision", workspaceSelection.Revision)
	logSendAcceptance(log, cmd, accepted, "admitted_to_dispatch_queue")

	if err := job.sink.Accepted(accepted); err != nil {
		return accepted, fmt.Errorf("message: emit accepted: %w", err)
	}
	return accepted, nil
}
