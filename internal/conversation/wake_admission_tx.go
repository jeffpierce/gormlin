package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitWakeTx shares wake admission with parent publication.
func (s *Store) admitWakeTx(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand, acceptedJSON []byte, digest, key string) (out seam.WakeAdmission, err error) {
	return s.admitWakeTxWithSource(ctx, producer, cmd, acceptedJSON, digest, key, false)
}

// admitWakeTxWithSource permits an original-parent source and a proven
// controlled-rollover destination only for the child-result publication owner.
// The tx parameter is unused (wave C removes it).
func (s *Store) admitWakeTxWithSource(ctx context.Context, producer *WorkProducer, cmd seam.WakeCreateCommand, _ []byte, digest, key string, rolloverSuccessor bool) (out seam.WakeAdmission, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if emptyWakeSelection(cmd) && producer.identity.Kind != "heartbeat.occurrence" {
		return out, admissionProtocol("wake_selection_missing", "This wake source has no provider selection provenance.")
	}
	f := s.flight()
	f.mu.Lock()
	for _, w := range f.wakes {
		if w.producerKey == key && w.command.CommandID == cmd.CommandID {
			f.mu.Unlock()
			return out, admissionConflict("command_used", "This producer command identity was already admitted as a wake.")
		}
	}
	f.mu.Unlock()
	if err = producer.validator(ctx, producer.identity, cmd.ProducerRevision); err != nil {
		return out, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The producer resource is unavailable.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if rolloverSuccessor {
		err = validateProducerWakeSource(ctx, producer.identity, cmd)
	} else {
		err = validateProducerWake(ctx, producer.identity, cmd)
	}
	if err != nil {
		return out, err
	}
	parentCoordinate := cmd.Destination
	if rolloverSuccessor {
		parentCoordinate = cmd.Source
	}
	if err = validateParentOrigin(ctx, cmd.ParentWorkOriginID, parentCoordinate); err != nil {
		return out, err
	}
	// Observed head, selection and attachment are provenance. The common inbox
	// dispatch resolves the conversation's current choice when it consumes a batch.
	created := time.Now().UTC()
	out = seam.WakeAdmission{SchemaVersion: seam.WakeAdmissionSchema, WorkOriginID: seam.NewOpaqueID(), CommandID: cmd.CommandID,
		OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: producer.identity,
		ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: cmd.ParentWorkOriginID, Source: cmd.Source, Destination: cmd.Destination,
		Binding: cmd.Binding, RouteModel: cmd.RouteModel, ConfigRevision: cmd.ExpectedConfigRevision, Upstream: cmd.Upstream,
		RequestDigest: digest, CreatedAt: created}
	f.mu.Lock()
	for _, w := range f.wakes {
		if w.admission.Destination.ConversationID == cmd.Destination.ConversationID &&
			w.admission.Destination.StandingAgentID == cmd.Destination.StandingAgentID && w.admission.WakeSequence > out.WakeSequence {
			out.WakeSequence = w.admission.WakeSequence
		}
	}
	out.WakeSequence++
	f.mu.Unlock()
	event := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: out.WorkOriginID, OperationID: out.OperationID,
		ReceiptID: out.ReceiptID, Producer: producer.identity, Source: cmd.Source, Destination: cmd.Destination, WakeSequence: out.WakeSequence, Input: cmd.Input}
	eventJSON, err := json.Marshal(event)
	if err != nil || len(eventJSON) > maxJournalPayload {
		return out, admissionProtocol("event_bounds", "The queued wake event exceeds the bounded durable size limit.")
	}
	f.mu.Lock()
	err = s.insertWakeInbox(ctx, f, producer.identity, cmd, out)
	if err == nil {
		f.wakes[out.WorkOriginID] = &wakeRecord{admission: out, command: cmd, producerKey: key}
	}
	f.mu.Unlock()
	if err != nil {
		return out, err
	}
	if err = registerWorkOrigin(out.WorkOriginID, producer.identity, cmd.ProducerRevision, dispatchOrigin{kind: wakeActionDiscriminator,
		operationID: out.OperationID, target: cmd.Destination, binding: cmd.Binding, routeModel: cmd.RouteModel, input: cmd.Input}); err != nil {
		s.withdrawWake(out.WorkOriginID, "origin_registration_failed")
		return out, err
	}
	frame, err := appendWorkFrameTx(ctx, out.WorkOriginID, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.Destination.ConversationID},
		OperationID: out.OperationID, SchemaVersion: seam.WorkQueuedSchema, EventKey: "work.queued", Payload: eventJSON, CreatedAt: created})
	if err != nil {
		s.withdrawWake(out.WorkOriginID, "queued_frame_failed")
		return out, err
	}
	out.Frame = frame.FrameCoordinate
	f.mu.Lock()
	if w := f.wakes[out.WorkOriginID]; w != nil {
		w.admission = out
	}
	f.mu.Unlock()
	return out, nil
}
