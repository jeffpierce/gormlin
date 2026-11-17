package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetHoldAnswerer installs the Jobs authority's answer to a worker waiting on
// a hold. It is set before work execution starts.
func (a *Authority) SetHoldAnswerer(answer func(context.Context, seam.OpaqueID, string) (bool, error)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.holdAnswers = answer
}

// steerNow delivers a steer to the addressed operation at once, the way a
// steer is meant to work: into the hold the worker is waiting on when it is
// waiting on one, otherwise into the provider's running turn when the
// provider can take input mid-turn. It reports false when neither applies or
// the provider definitely refused; the caller then queues the text for the
// operation's next boundary. A steer that may have reached the provider is
// never also queued, so it cannot arrive twice.
func (a *Authority) steerNow(ctx context.Context, req seam.LiveControlBegin) (seam.LiveControlCommand, bool) {
	operation := req.Target.OperationID
	a.mu.Lock()
	prior, replay := a.steersNow[req.CommandID]
	answer := a.holdAnswers
	live := a.live
	a.mu.Unlock()
	if replay {
		return prior, true
	}
	if live == nil || operation == "" {
		return seam.LiveControlCommand{}, false
	}
	_, current, handle, err := a.snapshotLiveInvocation(ctx, operation)
	if err != nil {
		return seam.LiveControlCommand{}, false
	}
	// The same qualification Stop uses: the actor must be allowed to control
	// this exact operation.
	qualified, err := live.store.Qualify(ctx, req.Actor, current)
	if err != nil {
		return seam.LiveControlCommand{}, false
	}
	log := a.logWith(operation, qualified.TraceID)
	if answer != nil {
		answered, answerErr := answer(ctx, operation, req.Text)
		if answered {
			log.Info("steer delivered", "receipt", true, "control_command_id", req.CommandID, "delivery", "hold_answer",
				"effect", "the worker's hold call returns with this text")
			return a.rememberSteerNow(req, qualified, seam.LiveControlAcknowledged, "hold_answered", true, seam.ProviderLiveResult{}), true
		}
		if answerErr != nil {
			log.Debug("steer: hold answer unavailable", "control_command_id", req.CommandID, "cause", answerErr.Error())
		}
	}
	if handle == nil || !current.Provider.CanSteer {
		log.Info("steer queued for the next boundary", "receipt", true, "control_command_id", req.CommandID,
			"provider_can_steer", handle != nil && current.Provider.CanSteer, "provider_phase", current.Provider.Phase)
		return seam.LiveControlCommand{}, false
	}
	native, applyErr := handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: req.CommandID, Expected: current.Provider,
		Action: seam.ProviderLiveSteer, Text: req.Text}, func(context.Context) error { return nil })
	switch {
	case native.Acknowledged:
		log.Info("steer delivered", "receipt", true, "control_command_id", req.CommandID, "delivery", "provider_turn",
			"turn_id", native.ReturnedTurnID, "effect", "the running turn received this text")
		return a.rememberSteerNow(req, qualified, seam.LiveControlAcknowledged, native.Reason, true, native), true
	case native.Issued && native.Reason != "steer_rejected":
		log.Warn("steer sent; the provider did not confirm it", "receipt", true, "control_command_id", req.CommandID,
			"reason", native.Reason, "effect", "the text may have reached the running turn and is not queued a second time")
		return a.rememberSteerNow(req, qualified, seam.LiveControlIssued, native.Reason, false, native), true
	}
	cause := native.Reason
	if applyErr != nil && cause == "" {
		cause = applyErr.Error()
	}
	log.Info("steer queued for the next boundary", "receipt", true, "control_command_id", req.CommandID,
		"provider_refusal", cause, "effect", "the provider did not take the text into the running turn")
	return seam.LiveControlCommand{}, false
}

// rememberSteerNow builds the settled command for a steer delivered at once
// and keeps it for later reads by its command id.
func (a *Authority) rememberSteerNow(req seam.LiveControlBegin, target seam.LiveControlTarget, state, reason string, acknowledged bool, native seam.ProviderLiveResult) seam.LiveControlCommand {
	now := time.Now().UTC()
	result := seam.LiveControlResult{State: state, Target: target, Reason: reason, Issued: true, Acknowledged: acknowledged,
		ReturnedTurnID: native.ReturnedTurnID, ObservedProvider: cleanProviderLiveState(native.State), FinishedAt: now}
	command := seam.LiveControlCommand{OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), CommandID: req.CommandID,
		ReceiptID: seam.NewOpaqueID(), Action: seam.LiveControlSteer, Text: req.Text, Actor: req.Actor, OriginalActor: req.Actor,
		Target: target, State: state, CreatedAt: now, UpdatedAt: now, Result: &result}
	a.mu.Lock()
	if a.steersNow == nil {
		a.steersNow = make(map[seam.OpaqueID]seam.LiveControlCommand)
	}
	a.steersNow[req.CommandID] = command
	a.mu.Unlock()
	return command
}
