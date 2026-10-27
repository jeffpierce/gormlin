package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func checkWakeStopCommand(command seam.WakeStopCommand) error {
	if !boundedIdentity(string(command.CommandID), 512) || !boundedIdentity(string(command.WakeWorkOriginID), 512) || command.ProducerRevision <= 0 {
		return admissionProtocol("wake_stop_shape", "The wake stop command is invalid.")
	}
	return nil
}

// ownedWake returns the wake this producer admitted; f.mu is held.
func (f *flightMemory) ownedWake(producer *WorkProducer, origin seam.OpaqueID) (*wakeRecord, error) {
	key, err := producerKey(producer.identity)
	if err != nil {
		return nil, err
	}
	w := f.wakes[origin]
	if w == nil || w.producerKey != key {
		return nil, conversationMissing("work_origin_missing")
	}
	return w, nil
}

// StopWakeTx withdraws a still-pending wake. The tx parameter is unused (wave
// C removes it). A wake whose delivery began is reported as already admitted.
func (s *Store) StopWakeTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, command seam.WakeStopCommand) (out seam.WakeStopReply, err error) {
	if s == nil {
		return out, admissionProtocol("transaction_owner", "The wake stop store is unavailable.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if err = checkWakeStopCommand(command); err != nil {
		return out, err
	}
	body, err := json.Marshal(command)
	if err != nil || len(body) > seam.MaxWorkCommandBytes {
		return out, admissionProtocol("wake_stop_bounds", "The wake stop command exceeds its bound.")
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	w, err := f.ownedWake(producer, command.WakeWorkOriginID)
	if err != nil {
		return out, err
	}
	if w.stop != nil {
		if !reflect.DeepEqual(w.stop.Command, command) {
			return out, admissionConflict("wake_stop_changed", "This wake origin already has a different stop request.")
		}
		saved := *w.stop
		return seam.WakeStopReply{Disposition: "stopped", Stop: &saved, Replayed: true}, nil
	}
	if w.admission.ProducerRevision != command.ProducerRevision {
		return out, admissionConflict("wake_stop_producer_revision", "The wake stop does not name the original producer revision.")
	}
	if err = qualifyChildStopProducer(ctx, nil, producer, command.ProducerRevision); err != nil {
		return out, err
	}
	r := f.inbox[command.WakeWorkOriginID]
	if r == nil {
		return out, conversationMissing("wake_pending_missing")
	}
	item := r.item
	if (item.State != "pending" && item.State != "failed" && item.State != "removed") || item.OperationID != "" || item.Cause == "provider_handoff_uncertain" {
		s.log.Info("conversation.wake.stop_refused", "module", "conversation", "work_origin_id", command.WakeWorkOriginID, "state", item.State, "reason", "already_admitted")
		return seam.WakeStopReply{Disposition: "already_admitted"}, nil
	}
	receipt := seam.WakeStopReceipt{SchemaVersion: seam.WakeStopSchema, StopID: seam.NewOpaqueID(), OperationID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(),
		Command: command, Producer: producer.identity, Destination: w.admission.Destination, Outcome: seam.OutcomeCancelled, CreatedAt: time.Now().UTC()}
	r.item.State, r.item.Cause, r.item.Revision = "removed", "source_withdrawn", r.item.Revision+1
	w.stop = &receipt
	s.log.Info("conversation.wake.stopped", "module", "conversation", "work_origin_id", command.WakeWorkOriginID, "from_state", item.State, "stop_id", receipt.StopID)
	return seam.WakeStopReply{Disposition: "stopped", Stop: &receipt}, nil
}

// StopWake is a standalone operator withdrawal.
func (s *Store) StopWake(ctx context.Context, producer *WorkProducer, command seam.WakeStopCommand) (out seam.WakeStopReply, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	return s.StopWakeTx(ctx, nil, producer, command)
}

func (s *Store) ReadWakeStop(_ context.Context, producer *WorkProducer, origin seam.OpaqueID) (*seam.WakeStopReceipt, error) {
	if err := producer.validFor(s); err != nil {
		return nil, err
	}
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	w, err := f.ownedWake(producer, origin)
	if err != nil {
		return nil, err
	}
	if w.stop == nil {
		return nil, nil
	}
	saved := *w.stop
	return &saved, nil
}
