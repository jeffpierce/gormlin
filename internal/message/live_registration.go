package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"sync"
)

// liveControlOwner shares Authority.mu. A registration belongs to one exact
// adapter invocation; an old callback can never mutate its replacement.
type liveControlOwner struct {
	controlWG   sync.WaitGroup
	store       seam.LiveControlStore
	foreground  seam.ForegroundCommandJobs
	jobs        seam.CommandJobs
	epoch       seam.OpaqueID
	invocations map[seam.OpaqueID]*liveInvocation
}
type liveInvocation struct {
	authority  *Authority
	op         *opState
	target     seam.LiveControlTarget
	handle     seam.ProviderLiveControl
	closed     bool
	finished   chan struct{}
	finalEvent seam.StreamEventType
	ordinary   bool
	host       *ordinaryControlState
}

func newLiveControlOwner(store seam.LiveControlStore, foreground seam.ForegroundCommandJobs, jobs seam.CommandJobs) *liveControlOwner {
	if store == nil {
		return nil
	}
	return &liveControlOwner{store: store, foreground: foreground, jobs: jobs, epoch: seam.NewOpaqueID(), invocations: make(map[seam.OpaqueID]*liveInvocation)}
}

func (a *Authority) beginLiveInvocation(job *dispatchJob, attr seam.UsageAttribution, req seam.DispatchRequest) (*seam.ProviderLiveControlHooks, func(seam.DispatchOutcome), error) {
	if a.live == nil {
		return nil, func(seam.DispatchOutcome) {}, nil
	}
	if a.journal == nil || job.cmd.Origin == nil {
		return nil, nil, errors.New("live control requires durable accepted origin")
	}
	origin := *job.cmd.Origin
	if origin.Work != nil {
		work := *origin.Work
		origin.Work = &work
	}
	principal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	usageInvocationID := seam.NewOpaqueID()
	target := seam.LiveControlTarget{
		PrincipalID: principal, OperationID: attr.OperationID, TraceID: attr.TraceID,
		AcceptedCommandID: attr.CommandID, AcceptedReceiptID: job.receiptID, ConfigRevision: attr.ConfigRevision,
		Conversation: seam.ConversationCoordinate{ConversationID: attr.ConversationID, StandingAgentID: attr.StandingAgentID, HeadID: attr.HeadID, Generation: attr.Generation},
		MessageID:    attr.MessageID, MessageGeneration: attr.MessageGeneration, Origin: origin,
		Binding: attr.SelectedBinding, CredentialReferenceID: attr.CredentialReferenceID,
		CredentialGeneration: attr.CredentialGeneration, CredentialSource: attr.CredentialSource,
		AuthClass: req.Credential.AuthClass(), NativeHome: job.provider.nativeHome,
		UsageAttemptID: attr.AttemptID, UsageInvocationID: usageInvocationID, BootEpoch: a.live.epoch,
		RegistrationID: seam.NewOpaqueID(), ControlGeneration: 1,
	}
	if target.NativeHome.IsZero() {
		if provider, ok := job.provider.adapter.(seam.NativeHomeProvider); ok {
			target.NativeHome = provider.NativeHomeAffinity()
		}
	}
	isOrdinary := attr.SelectedBinding.ExecutionMode == seam.ExecutionModeOrdinary
	if isOrdinary {
		host := newOrdinaryControlState()
		target.Host = ptrLiveHost(host.hostSnapshot())
		job.op.ordinary = host
	}
	invocation := &liveInvocation{authority: a, op: job.op, target: target, finished: make(chan struct{}), ordinary: isOrdinary}
	if isOrdinary {
		invocation.host = job.op.ordinary
	}
	a.mu.Lock()
	if a.closing || a.inFlight[attr.OperationID] != job.op || job.op.cancelRequested {
		a.mu.Unlock()
		return nil, nil, errors.New("live invocation owner unavailable")
	}
	if old := a.live.invocations[attr.OperationID]; old != nil && !old.closed {
		if !isOrdinary || !old.ordinary {
			a.mu.Unlock()
			return nil, nil, errors.New("live invocation already registered")
		}
		job.op.ordinary = old.host
		previousGeneration := old.target.ControlGeneration
		old.target = target
		if old.host == nil {
			old.host = newOrdinaryControlState()
		}
		old.host.providerAttemptFinished = false
		old.host.phase = "provider_request"
		if target.ControlGeneration <= previousGeneration {
			target.ControlGeneration = previousGeneration + 1
			old.target.ControlGeneration = target.ControlGeneration
		}
		old.target.Host = ptrLiveHost(old.host.hostSnapshot())
		a.mu.Unlock()
		return nil, func(result seam.DispatchOutcome) { finishOrdinaryInvocation(old, result) }, nil
	}
	a.live.invocations[attr.OperationID] = invocation
	a.mu.Unlock()
	a.logWith(attr.OperationID, attr.TraceID).Info("live control invocation opened", "receipt", true, "usage_attempt_id", attr.AttemptID, "registration_id", target.RegistrationID, "boot_epoch", target.BootEpoch)
	if isOrdinary {
		return nil, func(result seam.DispatchOutcome) { finishOrdinaryInvocation(invocation, result) }, nil
	}
	return &seam.ProviderLiveControlHooks{Register: invocation.register}, func(result seam.DispatchOutcome) {
		a.mu.Lock()
		invocation.finalEvent = result.TerminalEventType
		close(invocation.finished)
		a.mu.Unlock()
		_ = invocation.Close(context.Background(), "invocation_finished")
	}, nil
}

func ptrLiveHost(state seam.LiveHostState) *seam.LiveHostState {
	copy := state
	return &copy
}

func finishOrdinaryInvocation(v *liveInvocation, result ...seam.DispatchOutcome) {
	if v == nil || v.host == nil {
		return
	}
	a := v.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if v.closed || a.live.invocations[v.target.OperationID] != v {
		return
	}
	v.host.providerAttemptFinished = true
	v.host.phase = "host_tool_round"
	if len(result) > 0 && result[0].StopReason != seam.StopReasonToolUse {
		v.host.phase = "terminal_response_boundary"
	}
	v.target.Host = ptrLiveHost(v.host.hostSnapshot())
	v.target.ControlGeneration++
}

func retireOrdinaryInvocation(a *Authority, operation seam.OpaqueID, outcome seam.Outcome) {
	if a == nil || a.live == nil {
		return
	}
	a.mu.Lock()
	if v := a.live.invocations[operation]; v != nil && v.ordinary {
		switch outcome {
		case seam.OutcomeCompleted:
			v.finalEvent = seam.StreamMessageCompleted
		case seam.OutcomeCancelled:
			v.finalEvent = seam.StreamMessageCancelled
		case seam.OutcomeFailed:
			v.finalEvent = seam.StreamMessageFailed
		}
		v.closed = true
		close(v.finished)
		if v.host != nil {
			v.host.terminal = true
			v.host.phase = "terminal"
		}
		delete(a.live.invocations, operation)
	}
	a.mu.Unlock()
}

func (v *liveInvocation) currentLocked() bool {
	a := v.authority
	return !v.closed && a.live.invocations[v.target.OperationID] == v && a.inFlight[v.target.OperationID] == v.op
}
func (v *liveInvocation) register(ctx context.Context, handle seam.ProviderLiveControl) (seam.ProviderLiveControlRegistration, error) {
	if ctx == nil || handle == nil {
		return nil, errors.New("live provider registration missing")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Never call a provider capability while holding Authority.mu.
	state := handle.Snapshot()
	if err := validateProviderLiveState(state); err != nil {
		return nil, err
	}
	a := v.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if !v.currentLocked() {
		a.logWith(v.target.OperationID, v.target.TraceID).Debug("live provider registration dropped", "module", "message",
			"decision_point", "live_provider_registration", "registration_id", v.target.RegistrationID,
			"cause_type", "live_provider_registration_stale")
		return nil, errors.New("live provider registration stale")
	}
	if a.closing || v.op.cancelRequested || v.handle != nil {
		return nil, errors.New("live invocation cannot register provider control")
	}
	v.handle = handle
	v.target.ControlGeneration++
	v.target.Provider = cleanProviderLiveState(state)
	return v, nil
}
func (v *liveInvocation) Publish(ctx context.Context, state seam.ProviderLiveState) error {
	if ctx == nil {
		return errors.New("live publication context missing")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateProviderLiveState(state); err != nil {
		return err
	}
	a := v.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if !v.currentLocked() || v.handle == nil {
		return errors.New("live publication owner unavailable")
	}
	old := v.target.Provider
	if state.ParticipantID != old.ParticipantID {
		a.logWith(v.target.OperationID, v.target.TraceID).Debug("live provider publication rejected", "module", "message",
			"decision_point", "live_provider_publication", "registration_id", v.target.RegistrationID,
			"provider_revision", state.Revision, "current_revision", old.Revision, "cause_type", "participant_id_changed")
		return errors.New("live publication participant changed")
	}
	if state.Revision < old.Revision {
		a.logWith(v.target.OperationID, v.target.TraceID).Debug("live provider publication dropped", "module", "message",
			"decision_point", "live_provider_publication", "registration_id", v.target.RegistrationID,
			"provider_revision", state.Revision, "current_revision", old.Revision, "cause_type", "provider_revision_regressed")
		return nil
	}
	state = cleanProviderLiveState(state)
	v.target.Provider = state
	return nil
}
func (v *liveInvocation) Close(ctx context.Context, reason string) error {
	if ctx == nil {
		return errors.New("live close context missing")
	}
	a := v.authority
	a.mu.Lock()
	if v.closed {
		a.mu.Unlock()
		return nil
	}
	v.closed = true
	v.handle = nil
	v.target.ControlGeneration++
	if a.live.invocations[v.target.OperationID] == v {
		delete(a.live.invocations, v.target.OperationID)
	}
	target := v.target
	a.mu.Unlock()
	// Cause is fixed by the host; provider/private content never enters logs.
	a.logWith(target.OperationID, target.TraceID).Info("live control invocation closed", "receipt", true, "registration_id", target.RegistrationID, "usage_attempt_id", target.UsageAttemptID)
	return nil
}
func validateProviderLiveState(state seam.ProviderLiveState) error {
	if state.ParticipantID == "" || state.Revision == 0 {
		return errors.New("live provider identity missing")
	}
	switch state.Phase {
	case seam.ProviderLivePendingThread, seam.ProviderLivePendingTurn, seam.ProviderLiveRunning, seam.ProviderLiveStopping, seam.ProviderLiveTerminal, seam.ProviderLiveFailed, seam.ProviderLiveUnavailable:
	default:
		return errors.New("live provider phase invalid")
	}
	if state.CanSteer && (state.Phase != seam.ProviderLiveRunning || state.Session.ProviderSessionID == "" || state.Session.ProviderTurnID == "") {
		return errors.New("live provider capability unqualified")
	}
	return nil
}
func cleanProviderLiveState(state seam.ProviderLiveState) seam.ProviderLiveState {
	state.Session = seam.ProviderSession{ProviderSessionID: state.Session.ProviderSessionID, ProviderTurnID: state.Session.ProviderTurnID}
	return state
}
