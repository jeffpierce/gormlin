package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RestorePolicyPark registers the original operation after a qualified executor
// claim. It publishes no second acceptance and does not contact the provider.
// The worker waits for the original park's durable ruling before reacquisition.
func (a *Authority) RestorePolicyPark(ctx context.Context, operationID, parkID seam.OpaqueID, sink Sink) error {
	if !a.policyParks || sink == nil || !a.beginSend() {
		return errors.New("message: policy continuation authority is unavailable")
	}
	defer a.admissionWG.Done()
	a.mu.Lock()
	existing := a.inFlight[operationID]
	a.mu.Unlock()
	if existing != nil {
		return nil
	}
	claimer, ok := a.store.(seam.PolicyParkContinuationHost)
	reader, runtimeOK := a.store.(seam.PolicyParkRuntimeReader)
	if !ok || !runtimeOK {
		return errors.New("message: private policy continuation sources are unavailable")
	}
	claim, err := claimer.ClaimPolicyPark(ctx, operationID, parkID)
	if err != nil {
		return err
	}
	state, err := decodePolicyCheckpoint(claim.Checkpoint)
	if err != nil {
		return err
	}
	runtime, err := reader.ReadPolicyParkRuntime(ctx, operationID, parkID, state.Stream.StreamID)
	if err != nil {
		return err
	}
	job, err := restoredPolicyJob(claim, state, runtime, sink)
	if err != nil {
		return err
	}
	if state.summaryDiscarded != nil {
		a.logParkedSummaryDiscarded(job, parkID, "decode", state.summaryDiscarded)
	}
	if job.op.goalExecution != nil {
		// The durable acceptance holds the uncapped tier; re-apply the cap.
		capAgentGoalTier(job.op, *job.op.goalExecution, a.logWith(operationID, job.op.traceID))
	}
	if err = a.admitRestoredRole(ctx, job); err != nil {
		return err
	}
	if a.journal == nil {
		return errors.New("message: restored policy operation requires its durable journal")
	}
	job.sink = newJournalSink(sink, a.journal, job.cmd, job.op)
	wrapped := newSequencedSink(job.sink, job.op.configRevision, job.op, job.cmd, state.Stream.StreamID)
	if err = restorePolicyStream(wrapped, state.Stream, runtime.NextStreamSequence); err != nil {
		return err
	}
	job.policyStream = wrapped
	if !a.admitAgainstRecovery(job.op) {
		a.mu.Lock()
		duplicate := a.inFlight[operationID] != nil
		a.mu.Unlock()
		if duplicate {
			return nil
		}
		return conversationBusyError("a different local worker owns this conversation")
	}
	a.startRestoredTurn(ctx, job, parkID)
	a.mu.Lock()
	job.queuedAt = time.Now()
	a.cmdQueue = append(a.cmdQueue, job)
	a.queuedCount++
	select {
	case a.cmdWake <- struct{}{}:
	default:
	}
	a.mu.Unlock()
	// The restored operation is journal-admitted and parked: it counts as waiting on the person from here.
	a.notifyWork(job.op.conversationID)
	close(job.ready)
	a.logWith(operationID, job.op.traceID).Info("message: policy continuation restored",
		"park_id", parkID, "phase", claim.Checkpoint.Phase,
		"stream_id", state.Stream.StreamID, "next_sequence", runtime.NextStreamSequence,
		"accepted_reemitted", false, "provider_dispatch_attempted", false)
	return nil
}

func restoredPolicyJob(claim seam.PolicyParkContinuation, state policyCheckpointState, runtime seam.PolicyParkRuntime, sink Sink) (*dispatchJob, error) {
	accepted, cmd := claim.Accepted, claim.Command
	if accepted.OperationID != claim.Checkpoint.OperationID || claim.ParkID != claim.Checkpoint.PendingAttemptID ||
		accepted.Workspace == nil || accepted.RequestSettings == nil {
		return nil, errors.New("message: restored policy acceptance is incomplete")
	}
	canonical := state.Canonical
	if state.Outer != nil {
		canonical = *state.Outer
	}
	if runtime.WorkingTurns == nil && canonical.WorkingTurns != nil && canonical.WorkingTurns.Revision == 0 {
		initial := &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: cmd.Input}}}
		if policyJSONEqual(canonical.WorkingTurns, initial) {
			// Sequence zero is reconstructed from accepted input; durable
			// ordinary journal rows begin at one.
			runtime.WorkingTurns = initial
		}
	}
	if !policyJSONEqual(canonical.WorkingTurns, runtime.WorkingTurns) {
		return nil, errors.New("message: restored working turns differ from their durable source")
	}
	settings := runtime.GeneralSettings
	settings.WorkspaceRoot = accepted.Workspace.Path
	op := &opState{configRevision: accepted.ConfigRevision, permissionTier: accepted.PermissionTier, operatorGrant: accepted.OperatorGrant.Clone(), operationID: accepted.OperationID, traceID: accepted.TraceID,
		commandID: accepted.CommandID, conversationID: accepted.ConversationID, standingAgentID: accepted.StandingAgentID,
		binding: accepted.SelectedBinding, routeModel: seam.CloneRouteModelCoordinate(accepted.SelectedRouteModel),
		acceptedAt: accepted.CreatedAt, generalSettings: settings, requestSettings: seam.CloneModelRequestSettings(accepted.RequestSettings),
		workspaceRoot: accepted.Workspace.Path, workspaceSource: accepted.Workspace.Source, workspaceRevision: accepted.Workspace.Revision,
		journalAdmitted: true, dispatchStarted: true, parked: true, policyParkID: claim.ParkID,
		contextCompactionTrigger: state.ContextCompactionTrigger,
		hostGate:                 make(chan struct{}), hostCallsChanged: make(chan struct{}), forceContextSummary: state.ForceContextSummary,
		goalExecution: state.GoalExecution, goalControlEvents: state.GoalControlEvents,
		goalUnallocated: state.GoalUnallocated, goalUnallocatedReason: state.GoalUnallocatedReason,
		relatedGoalContext: state.RelatedGoalContext, relatedGoalContextRead: state.RelatedGoalContextRead}
	if accepted.ProviderSnapshot != nil {
		op.usageMetadata = accepted.ProviderSnapshot.Metadata
	}
	job := &dispatchJob{cmd: cmd, op: op, binding: accepted.SelectedBinding, routeModel: op.routeModel,
		acceptedAt: accepted.CreatedAt, dispatchStartedAt: state.DispatchStartedAt, receiptID: accepted.ReceiptID, policyAccepted: &accepted,
		ready: make(chan struct{}), sink: sink, policyRestore: &state, working: runtime.WorkingTurns,
		policyResponseParts: state.ResponseParts, usageAttemptIDs: state.UsageAttemptIDs,
		possibleProviderEffect: state.PossibleProviderEffect, policyLastEffect: state.LastActual,
		inboxBoundaryItems: state.InboxBoundaryItems, inboxBoundaryHumanInput: state.InboxBoundaryHumanInput,
		finalWorkingStart: state.FinalWorkingStart, nativeRefresh: state.NativeRefresh}
	op.inboxStartItems = state.InboxStartItems
	job.setLatestHumanInputID(state.LatestHumanInput)
	return job, nil
}

// logParkedSummaryDiscarded is the receipt of a parked summary that did not load
// cleanly at stage (decode or resume) and was thrown away before any of it was
// sent, per Jeff's ruling of 2026-12-02: the turn summarizes again.
func (a *Authority) logParkedSummaryDiscarded(job *dispatchJob, parkID seam.OpaqueID, stage string, err error) {
	cause := err.Error()
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Message != "" {
		cause = typed.UnderlyingCause.Message
	}
	a.logWith(job.op.operationID, job.op.traceID).Info("message: parked summary discarded", "receipt", true,
		"park_id", parkID, "conversation_id", job.cmd.ConversationID, "stage", stage, "cause", cause,
		"effect", "the turn summarizes again from the conversation as it is now")
}
