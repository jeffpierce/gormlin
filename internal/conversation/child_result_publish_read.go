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

func (s *Store) ReadChildResultPublication(ctx context.Context, producer *WorkProducer, resultID seam.OpaqueID) (seam.ChildResultPublication, error) {
	if err := producer.validFor(s); err != nil {
		return seam.ChildResultPublication{}, err
	}
	if !boundedIdentity(string(resultID), 512) {
		return seam.ChildResultPublication{}, admissionProtocol("child_result_id", "The child result identity is invalid.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ChildResultPublication{}, err
	}
	defer tx.Close()
	return s.readChildPublicationTx(ctx, tx, producer, resultID)
}

func (s *Store) readChildPublicationTx(ctx context.Context, q catalogReader, producer *WorkProducer, resultID seam.OpaqueID) (out seam.ChildResultPublication, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	var commandID, wakeID, request, digest, body, created string
	err = q.QueryRow(ctx, `SELECT command_id,wake_origin_id,request_json,request_digest,publication_json,created_at FROM child_result_deliveries WHERE result_id=? AND producer_key=?`, resultID, key).Scan(&commandID, &wakeID, &request, &digest, &body, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return out, conversationMissing("child_publication_missing")
	}
	if err != nil {
		return out, err
	}
	if len(body) > maxJournalPayload || len(request) > maxJournalPayload || len(body)+len(request) > 16<<20 {
		return out, admissionProtocol("child_publication_bounds", "The saved publication exceeds its read bound.")
	}
	cmd, actual, err := decodeChildPublicationRequest(request)
	if err != nil {
		return out, err
	}
	if actual != digest || cmd.ResultID != resultID || string(cmd.CommandID) != commandID {
		return out, admissionProtocol("child_publication_digest", "The publication command identity or digest is invalid.")
	}
	if json.Unmarshal([]byte(body), &out) != nil {
		return out, admissionProtocol("child_publication_corrupt", "The saved publication receipt is invalid.")
	}
	timestamp, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return out, err
	}
	_, _, chain, destinationErr := childResultDestinationTx(ctx, q, cmd.Parent)
	if destinationErr != nil {
		return out, destinationErr
	}
	_, chainDestination := chain[out.Wake.Destination.ConversationID]
	destinationMatches := out.Wake.Destination == cmd.Parent || (chainDestination && out.Wake.Destination.StandingAgentID == cmd.Parent.StandingAgentID)
	if out.SchemaVersion != seam.ChildResultPublicationSchema || out.ResultID != resultID || out.CommandID != cmd.CommandID || out.RequestDigest != digest || string(out.Wake.WorkOriginID) != wakeID ||
		!boundedIdentity(string(out.ReceiptID), 512) || out.CreatedAt.IsZero() || !out.CreatedAt.Equal(timestamp) || out.Wake.Source != cmd.Parent || !destinationMatches || out.Wake.Binding != cmd.Binding || out.Wake.ConfigRevision != cmd.ExpectedConfigRevision || out.Wake.ProducerRevision != cmd.ProducerRevision {
		return out, admissionProtocol("child_publication_association", "The publication receipt does not match its command.")
	}
	obs, err := readChildResultTx(ctx, q, producer, resultID)
	if err != nil {
		return out, err
	}
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return out, admissionProtocol("local_abandon_capture_only", "Local abandonment is an unknown outcome. It has no parent publication receipt; explicitly retry the task after acknowledging the unknown remote effects.")
	}
	if out.ResultReceiptID != obs.ReceiptID || out.Wake.Producer != producer.identity || out.Wake.ParentWorkOriginID == nil || *out.Wake.ParentWorkOriginID != obs.ChildWorkOriginID ||
		out.Wake.Source.ConversationID != obs.Parent.ConversationID || out.Wake.Source.StandingAgentID != obs.Parent.StandingAgentID || out.Wake.Destination.StandingAgentID != obs.Parent.StandingAgentID {
		return out, admissionProtocol("child_publication_parent", "The publication does not belong to this result and parent.")
	}
	w := &WorkDispatch{store: s, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: out.Wake.WorkOriginID}}
	origin, err := w.loadOrigin(ctx, q)
	if err != nil {
		return out, err
	}
	input, _, err := childResultInput(obs)
	if err != nil {
		return out, err
	}
	if !reflect.DeepEqual(origin.input, input) {
		// Publications saved before final-text delivery carry the whole observation.
		if legacy, lerr := legacyChildResultInput(obs); lerr == nil && reflect.DeepEqual(origin.input, legacy) {
			s.log.Debug("conversation.child.result_publication_legacy_input", "module", "conversation", "result_id", obs.ResultID, "wake_origin_id", out.Wake.WorkOriginID)
			input = legacy
		}
	}
	if origin.kind != "wake" || origin.operationID != out.Wake.OperationID || origin.target != out.Wake.Destination || !reflect.DeepEqual(origin.input, input) {
		return out, admissionProtocol("child_publication_wake", "The parent wake does not contain this exact child result.")
	}
	var wakeJSON string
	if err = q.QueryRow(ctx, "SELECT result_json FROM work_origins WHERE work_origin_id=? AND producer_key=?", out.Wake.WorkOriginID, key).Scan(&wakeJSON); err != nil {
		return out, err
	}
	var savedWake seam.WakeAdmission
	if len(wakeJSON) > maxJournalPayload || json.Unmarshal([]byte(wakeJSON), &savedWake) != nil || !reflect.DeepEqual(savedWake, out.Wake) {
		return out, admissionProtocol("child_publication_wake", "The publication and saved wake receipts disagree.")
	}
	if err = validateChildPublicationFrames(ctx, q, out, obs, input); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	return out, nil
}

func validateChildPublicationFrames(ctx context.Context, q catalogReader, p seam.ChildResultPublication, obs seam.ChildResultObservation, input seam.Content) error {
	expectedResult := seam.ChildResultEvent{SchemaVersion: seam.ChildResultEventSchema, PublicationReceiptID: p.ReceiptID, WakeWorkOriginID: p.Wake.WorkOriginID, WakeOperationID: p.Wake.OperationID, Observation: obs}
	expectedQueued := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: p.Wake.WorkOriginID, OperationID: p.Wake.OperationID, ReceiptID: p.Wake.ReceiptID, Producer: p.Wake.Producer, Source: p.Wake.Source, Destination: p.Wake.Destination, WakeSequence: p.Wake.WakeSequence, Input: input}
	for _, item := range []struct {
		coordinate    seam.FrameCoordinate
		schema, event string
		payload       any
	}{
		{p.ResultFrame, seam.ChildResultEventSchema, "child.result", expectedResult}, {p.Wake.Frame, seam.WorkQueuedSchema, "work.queued", expectedQueued},
	} {
		frame, err := scanFrame(q.QueryRow(ctx, `SELECT frame_id,conversation_id,conversation_sequence,operation_id,schema_version,event_key,payload_json,created_at FROM conversation_frames WHERE frame_id=?`, item.coordinate.FrameID))
		if err != nil {
			return err
		}
		body, err := json.Marshal(item.payload)
		if err != nil {
			return err
		}
		if len(frame.Payload) > maxJournalPayload || frame.FrameCoordinate != item.coordinate || frame.ConversationID != p.Wake.Destination.ConversationID || frame.OperationID != p.Wake.OperationID || frame.SchemaVersion != item.schema || frame.EventKey != item.event || string(frame.Payload) != string(body) {
			return admissionProtocol("child_publication_frame", "The saved parent frame differs from its result publication.")
		}
	}
	return nil
}
