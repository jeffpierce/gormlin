package workercontrol

import "github.com/jeffpierce/gormlin/internal/seam"

func projectCommand(command seam.LiveControlCommand) *commandReply {
	out := &commandReply{CommandID: command.CommandID, ReceiptID: command.ReceiptID, Action: command.Action,
		OperationID: command.Target.OperationID, State: command.State}
	if result := command.Result; result != nil {
		out.State, out.Reason, out.Disposition = result.State, result.Reason, result.Disposition
		out.Issued, out.Acknowledged, out.TerminalObserved, out.NoEffect = result.Issued, result.Acknowledged, result.TerminalObserved, result.NoEffect
		out.WithdrawnHold, out.MovedJobIDs = result.WithdrawnHold, result.MovedJobIDs
		out.LocalCancellationRequested, out.RequestHandedOff = result.LocalCancellationRequested, result.RequestHandedOff
		if result.Failure != nil {
			out.Failure = &compactFailure{Source: boundedText(result.Failure.Source, 80), Code: boundedText(result.Failure.Code, 80),
				Message: boundedText(result.Failure.Message, 240)}
		}
		if delivery := result.SteerDelivery; delivery != nil {
			out.SteerDelivery = &steerDeliverySummary{Mode: delivery.Mode, Boundary: string(delivery.Boundary), HandedOff: !delivery.HandedAt.IsZero()}
		}
		out.DetachObserved = result.Detach != nil
		if result.Detach != nil {
			action := result.Detach.Action
			observation := &detachObservation{ReplayIdentityObservation: boundedDetachCode(action.ReplayIdentityObservation),
				ProgressObservation: boundedDetachCode(action.ProgressObservation)}
			for _, code := range action.Receipt.ReplayIdentityUncertainties {
				if bounded := boundedDetachCode(code); bounded != "" {
					observation.ReplayIdentityUncertainties = append(observation.ReplayIdentityUncertainties, bounded)
				}
			}
			if observation.ReplayIdentityObservation != "" || observation.ProgressObservation != "" || len(observation.ReplayIdentityUncertainties) > 0 {
				out.DetachObservation = observation
			}
		}
	}
	return out
}

func boundedDetachCode(value string) string {
	switch value {
	case seam.JobReplayPriorGlobalUnknown, seam.JobReplayPriorTargetUnknown,
		seam.JobReplayPriorTargetAndGlobalUnknown, seam.JobReplayPriorConflict,
		seam.JobProgressPriorUnknown:
		return value
	default:
		return ""
	}
}
