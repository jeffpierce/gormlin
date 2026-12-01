package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Finish(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, result seam.LiveControlResult) error {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	command, err := f.loadLiveLocked(actor, commandID)
	if errors.Is(err, errNotFound) {
		return admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return err
	}
	if zeroLiveControlTarget(result.Target) {
		result.Target = command.Target
	}
	if result.State == "" {
		switch {
		case result.TerminalObserved:
			result.State = seam.LiveControlTerminal
		case result.Acknowledged:
			result.State = seam.LiveControlAcknowledged
		case result.Issued:
			result.State = seam.LiveControlIssued
		case result.NoEffect:
			result.State = seam.LiveControlRefused
		case result.LocalCancellationRequested || result.ObservedProvider.ParticipantID != "" || result.TerminalStatus != "" || result.ReturnedTurnID != "":
			result.State = command.State
		default:
			return errors.New("live control result has no durable state")
		}
	}
	if cause := liveControlFinishInconsistency(command.State, result); cause != "" && s.log != nil {
		s.log.Debug("conversation.live_control.result_inconsistent", "module", "conversation", "command_id", commandID, "cause", cause)
	}
	if err = validateLiveControlFinish(command.Action, command.State, result); err != nil {
		return err
	}
	rec := f.live[commandID]
	if command.Result != nil {
		merged, mergeErr := mergeLiveControlResult(*command.Result, result)
		if mergeErr != nil {
			return mergeErr
		}
		mergedJSON, marshalErr := json.Marshal(merged)
		if marshalErr != nil {
			return marshalErr
		}
		oldJSON, oldErr := json.Marshal(*command.Result)
		if oldErr != nil {
			return oldErr
		}
		if string(oldJSON) == string(mergedJSON) {
			return nil
		}
		previousState := command.State
		now := time.Now().UTC()
		rec.cmd.State, rec.cmd.UpdatedAt, rec.cmd.Result = merged.State, now, &merged
		rec.addTransition(rec.cmd, previousState, merged.State, "finish_enrichment", &merged)
		s.log.Info("conversation.live_control.finished", "module", "conversation", "command_id", commandID, "from_state", previousState, "to_state", merged.State, "kind", "finish_enrichment")
		return nil
	}
	now := time.Now().UTC()
	previousState := command.State
	rec.cmd.UpdatedAt, rec.cmd.State, rec.cmd.Result = now, result.State, &result
	rec.addTransition(rec.cmd, previousState, result.State, "finish", &result)
	s.log.Info("conversation.live_control.finished", "module", "conversation", "command_id", commandID, "from_state", previousState, "to_state", result.State, "kind", "finish")
	return nil
}

func mergeLiveControlResult(old, next seam.LiveControlResult) (seam.LiveControlResult, error) {
	out := old
	out.LocalCancellationRequested = old.LocalCancellationRequested || next.LocalCancellationRequested
	out.Issued = old.Issued || next.Issued
	out.Acknowledged = old.Acknowledged || next.Acknowledged
	out.TerminalObserved = old.TerminalObserved || next.TerminalObserved
	out.NoEffect = old.NoEffect || next.NoEffect
	out.RequestHandedOff = old.RequestHandedOff || next.RequestHandedOff
	if old.SteerDelivery == nil {
		out.SteerDelivery = next.SteerDelivery
	} else if next.SteerDelivery != nil {
		mergedDelivery := *old.SteerDelivery
		if mergedDelivery.Boundary == "" {
			mergedDelivery.Boundary = next.SteerDelivery.Boundary
		}
		if mergedDelivery.DeliveryUsageAttemptID == "" {
			mergedDelivery.DeliveryUsageAttemptID = next.SteerDelivery.DeliveryUsageAttemptID
		}
		if mergedDelivery.DeliveryInvocationID == "" {
			mergedDelivery.DeliveryInvocationID = next.SteerDelivery.DeliveryInvocationID
		}
		if mergedDelivery.HandedAt.IsZero() {
			mergedDelivery.HandedAt = next.SteerDelivery.HandedAt
		}
		out.SteerDelivery = &mergedDelivery
	}
	if old.Detach == nil {
		out.Detach = next.Detach
	} else if next.Detach != nil {
		out.Detach = next.Detach
	}
	if next.State == seam.LiveControlDetached && out.State == seam.LiveControlInterrupted && next.Detach != nil {
		out.State = seam.LiveControlDetached
	} else if next.State == seam.LiveControlRefused && next.NoEffect && out.State == seam.LiveControlInterrupted && next.Detach != nil && next.Detach.Action.State == seam.JobActionCompletedBeforeDetach {
		out.State = seam.LiveControlRefused
	} else if next.State == seam.LiveControlTerminal && out.State == seam.LiveControlInterrupted {
		out.State = seam.LiveControlTerminal
	} else if next.State != "" && liveControlStateRank(next.State) > liveControlStateRank(out.State) {
		out.State = next.State
	}
	if next.Reason != "" {
		out.Reason = next.Reason
	}
	if next.Failure != nil {
		out.Failure = next.Failure
	}
	if next.PriorFailure != nil {
		out.PriorFailure = next.PriorFailure
	}
	if next.ReturnedTurnID != "" {
		out.ReturnedTurnID = next.ReturnedTurnID
	}
	if next.TerminalStatus != "" {
		out.TerminalStatus = next.TerminalStatus
	}
	if old.ObservedProvider.ParticipantID == "" {
		out.ObservedProvider = next.ObservedProvider
	} else if next.ObservedProvider.ParticipantID != "" {
		out.ObservedProvider = next.ObservedProvider
	}
	if !next.FinishedAt.IsZero() && next.FinishedAt.After(out.FinishedAt) {
		out.FinishedAt = next.FinishedAt
	}
	return out, nil
}
