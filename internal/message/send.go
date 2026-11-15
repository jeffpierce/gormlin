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
	keepWorkSlot := false
	var slotOwner *opState
	if cmd.Origin != nil && cmd.Origin.Work != nil {
		slotOwner = &opState{}
		if !a.reserveWorkAdmissionSlot(slotOwner) {
			a.logWith(operationID, traceID).Warn("message: work admission capacity held", "module", "message", "command_id", cmd.CommandID,
				"limit", maxPendingWorkAdmissions, "effect", "this work has not entered admission and may be retried")
			return seam.Accepted{}, conversationBusyError("Too many work admissions are being reconciled; retry when capacity is available.")
		}
		defer func() {
			if !keepWorkSlot {
				a.releaseWorkAdmissionSlot(slotOwner)
			}
		}()
	}
	if err := bindMessageOwners(ctx, operationID); err != nil {
		return seam.Accepted{}, err
	}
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
	if revisionErr != nil {
		typed := policyUnavailable(revisionErr)
		return a.emitRejection(ctx, cmd, env, typed, sink, decide, log, "admission_config")
	}
	if settingsErr != nil {
		typed := policyUnavailable(settingsErr)
		return a.emitRejection(ctx, cmd, env, typed, sink, decide, log, "admission_config")
	}
	// Route-pool choice and runtime acquisition may have effects. Reserve the
	// exact operation immediately before the first of those calls.
	if err := markMessageReservation(ctx, operationID); err != nil {
		return seam.Accepted{}, err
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
	if typedErr == nil {
		typedErr = expectedJobCredentialFailure(cmd.ExpectedCredentialReference, provider)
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
		windowChoice := ""
		if typedErr == nil {
			var endpoint seam.SurfaceEndpoint
			if cmd.Origin != nil {
				endpoint = cmd.Origin.Endpoint
			}
			var readErr error
			if windowChoice, readErr = a.readWindowChoice(ctx, endpoint, cmd.ConversationID); readErr != nil {
				typed := policyUnavailable(readErr)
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
				seam.ApplyAccountRequestPolicies(requestSettings, settings, binding.AccountID, windowChoice)
			}
		}
	}
	permissionTier, tierErr := seam.ResolveConfiguredPermissionTier(settings, cmd.ConversationID, cmd.StandingAgentID, revision)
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
		return a.emitRejection(ctx, cmd, env, *typedErr, sink, decide, log, "validation")
	}

	// Admission: append to the unbounded FIFO; this never waits on dispatch.
	// The durable command carries the SAME host-minted operation, trace and
	// selected settings revision as its acceptance for GUI and work ingress.
	cmd.Envelope = env
	cmd.SchemaVersion = seam.SchemaSendCommand
	receiptID := seam.NewOpaqueID()
	op := &opState{configRevision: revision, permissionTier: permissionTier, workspaceRoot: settings.WorkspaceRoot, workspaceSource: workspaceSelection.Source, workspaceRevision: workspaceSelection.Revision, standingAgentID: cmd.StandingAgentID, conversationID: cmd.ConversationID, operationID: operationID, traceID: traceID, commandID: cmd.CommandID, binding: binding, routeModel: routeModel, generalSettings: settings, acceptedAt: now}
	if slotOwner != nil {
		op.workAdmissionSlot = true
		slotOwner.workAdmissionSlot = false
		slotOwner = op
	}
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
		return a.emitRejection(ctx, cmd, env, typed, sink, decide, log, "recovery")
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
	// Retain the exact owner before rethrowing an entered callback panic. The
	// panic value itself is never logged or replaced with a synthetic refusal.
	defer func() {
		if value := recover(); value != nil {
			if pending, ok := value.(retainedGUIPanic); ok {
				if retained, _ := a.retainInboxStart(ctx, job, pending.accepted, pooled); retained != nil {
					providerTransferred = true
				}
				panic(pending.value)
			}
			if pending, ok := value.(retainedWorkPanic); ok {
				a.mu.Lock()
				op.pendingWork = &pendingWorkAttempt{job: job, accepted: pending.accepted, pooled: pooled, owner: pending.owner}
				a.mu.Unlock()
				providerTransferred, keepWorkSlot = true, true
				panic(pending.value)
			}
			panic(value)
		}
	}()
	accepted, existing, admissionErr := a.admitCurrentHead(ctx, job, accepted, admit, log)
	return a.finishSendAdmission(ctx, job, accepted, existing, admissionErr, decide, pooled, log, &providerTransferred, &keepWorkSlot)
}
