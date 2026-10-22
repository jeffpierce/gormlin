package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) Finish(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID, result seam.LiveControlResult) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	command, err := loadLiveControlTx(ctx, tx, actor, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return err
	}
	if command.OriginalActor.PrincipalID != actor.PrincipalID {
		return admissionProtocol("live_control_principal", "The live-control command belongs to another principal.")
	}
	if zeroLiveControlTarget(result.Target) {
		result.Target = command.Target
	}
	if !sameLiveControlTarget(command.Target, result.Target) {
		return admissionConflict("live_control_target_changed", "The live-control result names a different target.")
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
	if err = validateDetachResult(command, result); err != nil {
		return err
	}
	if err = validateLiveControlFinish(command.Action, command.State, result); err != nil {
		return err
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return err
	}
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
			return tx.Commit()
		}
		previousState := command.State
		now := time.Now().UTC()
		if _, err = tx.Exec(ctx, `UPDATE live_control_commands SET state=?,updated_at=?,result_json=?,handed_at=? WHERE command_id=?`, merged.State, now.Format(time.RFC3339Nano), string(mergedJSON), queuedHandoffTime(merged), string(commandID)); err != nil {
			return err
		}
		command.State, command.UpdatedAt, command.Result = merged.State, now, &merged
		if err = appendLiveControlTransition(ctx, tx, command, previousState, merged.State, "finish_enrichment", &merged); err != nil {
			return err
		}
		return tx.Commit()
	}
	now := time.Now().UTC()
	previousState := command.State
	if _, err = tx.Exec(ctx, `UPDATE live_control_commands SET state=?,updated_at=?,result_json=?,handed_at=? WHERE command_id=?`, result.State, now.Format(time.RFC3339Nano), string(resultJSON), queuedHandoffTime(result), string(commandID)); err != nil {
		return err
	}
	command.UpdatedAt, command.State = now, result.State
	if err = appendLiveControlTransition(ctx, tx, command, previousState, result.State, "finish", &result); err != nil {
		return err
	}
	return tx.Commit()
}

func validateDetachResult(command seam.LiveControlCommand, result seam.LiveControlResult) error {
	if result.Detach == nil {
		if result.State == seam.LiveControlDetached || command.Action == seam.LiveControlDetach && command.State == seam.LiveControlUncertain && result.NoEffect {
			return admissionConflict("live_control_detach", "Resolving detach requires its retained job action.")
		}
		return nil
	}
	if command.Action != seam.LiveControlDetach || command.Waiter == nil {
		return admissionConflict("live_control_detach", "Only a selected Detach command may retain a job admission.")
	}
	admission := result.Detach
	if admission.Job.JobTarget != command.Waiter.JobTarget || admission.Waiter.JobWaiterIdentity != command.Waiter.JobWaiterIdentity || admission.Job.ReceiptID == "" {
		return admissionConflict("live_control_detach", "The detach admission changed its selected job or waiter.")
	}
	if admission.Job.Producer.PrincipalID != command.Target.PrincipalID || admission.Job.Producer.OperationID != command.Target.OperationID || admission.Job.Producer.UsageAttemptID != command.Target.UsageAttemptID {
		return admissionConflict("live_control_detach", "The detach admission job is outside the accepted source operation.")
	}
	receipt := admission.Action.Receipt
	if receipt.CommandID != command.CommandID || receipt.ReceiptID == "" || receipt.JobTarget != command.Waiter.JobTarget || receipt.Action != "detach" || receipt.Waiter == nil || *receipt.Waiter != *command.Waiter {
		return admissionConflict("live_control_detach", "The detach action does not match the exact selected command.")
	}
	if admission.Action.State == seam.JobActionDetached && (admission.Waiter.TransferCommandID != command.CommandID || admission.Waiter.TransferReceiptID != receipt.ReceiptID) {
		return admissionConflict("live_control_detach", "The waiter transfer does not match the retained action.")
	}
	if result.State == seam.LiveControlDetached && admission.Action.State != seam.JobActionDetached {
		return admissionConflict("live_control_detach", "Detached control lacks a retained detached action.")
	}
	if result.NoEffect && admission.Action.State != seam.JobActionCompletedBeforeDetach {
		return admissionConflict("live_control_detach", "No-effect detach requires completed-before-transfer evidence.")
	}
	return nil
}

func mergeLiveControlResult(old, next seam.LiveControlResult) (seam.LiveControlResult, error) {
	if !zeroLiveControlTarget(old.Target) && !sameLiveControlTarget(old.Target, next.Target) {
		return old, admissionConflict("live_control_target_changed", "The live-control result names a different target.")
	}
	if old.NoEffect && (next.Issued || next.Acknowledged || next.LocalCancellationRequested) {
		return old, admissionConflict("live_control_effect", "A no-effect receipt cannot later claim an issued effect.")
	}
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
		if old.SteerDelivery.QueueSequence != next.SteerDelivery.QueueSequence ||
			old.SteerDelivery.SourceUsageAttemptID != next.SteerDelivery.SourceUsageAttemptID ||
			(old.SteerDelivery.DeliveryUsageAttemptID != "" &&
				next.SteerDelivery.DeliveryUsageAttemptID != "" &&
				old.SteerDelivery.DeliveryUsageAttemptID != next.SteerDelivery.DeliveryUsageAttemptID) {
			return old, admissionConflict("live_control_delivery", "The ordinary Steer delivery receipt changed its queue or usage identity.")
		}
		if err := sameQueuedDeliveryFacts(*old.SteerDelivery, *next.SteerDelivery); err != nil {
			return old, err
		}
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
		if !sameDetachFacts(*old.Detach, *next.Detach) {
			return old, admissionConflict("live_control_detach", "The detach admission identity changed after recording.")
		}
		out.Detach = next.Detach
	}
	if next.State == seam.LiveControlDetached && out.State == seam.LiveControlUncertain && next.Detach != nil {
		out.State = seam.LiveControlDetached
	} else if next.State == seam.LiveControlRefused && next.NoEffect && out.State == seam.LiveControlUncertain && next.Detach != nil && next.Detach.Action.State == seam.JobActionCompletedBeforeDetach {
		out.State = seam.LiveControlRefused
	} else if next.State == seam.LiveControlTerminal && out.State == seam.LiveControlUncertain {
		out.State = seam.LiveControlTerminal
	} else if next.State != "" && liveControlStateRank(next.State) > liveControlStateRank(out.State) {
		out.State = next.State
	}
	if out.NoEffect && (out.RequestHandedOff || out.Issued || out.Acknowledged || out.LocalCancellationRequested) {
		return old, admissionConflict("live_control_effect", "A no-effect receipt cannot coexist with an issued effect.")
	}
	if old.Reason != "" && next.Reason != "" && old.Reason != next.Reason && old.State == next.State && !(next.TerminalObserved && !old.TerminalObserved) {
		return old, admissionConflict("live_control_finish_changed", "The live-control reason changed without a new state or terminal observation.")
	}
	if next.Reason != "" {
		out.Reason = next.Reason
	}
	if old.ReturnedTurnID != "" && next.ReturnedTurnID != "" && old.ReturnedTurnID != next.ReturnedTurnID {
		return old, admissionConflict("live_control_finish_changed", "The returned provider turn changed after recording.")
	}
	if out.ReturnedTurnID == "" {
		out.ReturnedTurnID = next.ReturnedTurnID
	}
	if old.TerminalStatus != "" && next.TerminalStatus != "" && old.TerminalStatus != next.TerminalStatus {
		return old, admissionConflict("live_control_finish_changed", "The provider terminal status changed after recording.")
	}
	if out.TerminalStatus == "" {
		out.TerminalStatus = next.TerminalStatus
	}
	if old.ObservedProvider.ParticipantID == "" {
		out.ObservedProvider = next.ObservedProvider
	} else if next.ObservedProvider.ParticipantID != "" {
		if old.ObservedProvider.ParticipantID != next.ObservedProvider.ParticipantID || next.ObservedProvider.Revision < old.ObservedProvider.Revision {
			return old, admissionConflict("live_control_provider_state", "The observed provider state moved backwards or changed participant.")
		}
		if next.ObservedProvider.Revision > old.ObservedProvider.Revision {
			out.ObservedProvider = next.ObservedProvider
		}
	}
	if !next.FinishedAt.IsZero() && next.FinishedAt.After(out.FinishedAt) {
		out.FinishedAt = next.FinishedAt
	}
	return out, nil
}

func sameDetachFacts(a, b seam.JobDetachAdmission) bool {
	if a.Job.JobID != "" && a.Job.JobID != b.Job.JobID || a.Job.JobAttemptID != "" && a.Job.JobAttemptID != b.Job.JobAttemptID || a.Job.ReceiptID != "" && a.Job.ReceiptID != b.Job.ReceiptID {
		return false
	}
	if a.Job.Producer.OperationID != "" && !reflect.DeepEqual(a.Job.Producer, b.Job.Producer) {
		return false
	}
	if a.Waiter.JobID != "" && a.Waiter.JobWaiterIdentity != b.Waiter.JobWaiterIdentity || a.Waiter.TransferCommandID != "" && a.Waiter.TransferCommandID != b.Waiter.TransferCommandID || a.Waiter.TransferReceiptID != "" && a.Waiter.TransferReceiptID != b.Waiter.TransferReceiptID {
		return false
	}
	if a.Action.Receipt.CommandID != "" && a.Action.Receipt.CommandID != b.Action.Receipt.CommandID || a.Action.Receipt.ReceiptID != "" && a.Action.Receipt.ReceiptID != b.Action.Receipt.ReceiptID {
		return false
	}
	if a.Action.Receipt.Waiter != nil && (b.Action.Receipt.Waiter == nil || *a.Action.Receipt.Waiter != *b.Action.Receipt.Waiter) {
		return false
	}
	return true
}
