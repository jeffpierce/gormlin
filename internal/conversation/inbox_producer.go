package conversation

import (
	"context"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// insertWakeInbox queues the inbox item of an admitted wake. f.mu is held.
func (s *Store) insertWakeInbox(ctx context.Context, f *flightMemory, producer seam.WorkProducerIdentity, cmd seam.WakeCreateCommand, wake seam.WakeAdmission) error {
	origin, source := cmd.InboxOrigin, cmd.InboxSourceRef
	if origin == "" {
		origin = "wake"
	}
	goalProducer := origin == "goal" && source != "" &&
		(producer.Kind == GoalCommandWorkProducerKind || producer.Kind == MessageWorkProducerKind)
	if origin != "agent" && origin != "job" && origin != "wake" && !goalProducer && !(origin == "operator" && producer.Kind == "review.feedback") {
		return admissionProtocol("inbox_origin", "Invalid producer inbox origin.")
	}
	if source == "" {
		source = fmt.Sprintf("%s %s", producer.Kind, producer.ResourceID)
	}
	coordinate, err := coordinateTx(ctx, nil, wake.Destination.ConversationID)
	if err != nil {
		return err
	}
	send := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand}, CommandID: wake.CommandID,
		StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID, ConversationHeadID: coordinate.HeadID,
		ExpectedConversationGeneration: int(coordinate.Generation), MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: cmd.Input, Stream: true, ModelBindingID: cmd.Binding.ModelBindingID, ExecutionMode: cmd.Binding.ExecutionMode}
	if cmd.RouteModel != nil {
		choice := cmd.RouteModel.RouteModelIntent
		send.RouteModel = &choice
		send.ModelBindingID = ""
		send.ExecutionMode = choice.ExecutionMode
	}
	sequence := f.nextInboxSequence()
	item := seam.InboxItem{ItemID: wake.WorkOriginID, ConversationID: coordinate.ConversationID, Origin: origin, SourceRef: source,
		Content: cmd.Input, State: "pending", Revision: 1, ArrivalSequence: sequence, CreatedAt: wake.CreatedAt, Send: &send}
	f.inbox[wake.WorkOriginID] = &inboxRecord{item: item, principal: producer.PrincipalID}
	s.log.Info("conversation.inbox.wake_queued", "module", "conversation", "item_id", wake.WorkOriginID, "conversation_id", coordinate.ConversationID,
		"origin", origin, "producer_kind", producer.Kind, "arrival_sequence", sequence)
	return nil
}

// ListPendingInboxOwners activates conversations through the current host endpoint.
// The producer item keeps its own identity; no UI attachment owns its lifetime.
func (s *Store) ListPendingInboxOwners(ctx context.Context, endpoint seam.SurfaceEndpoint) ([]seam.AttachmentCoordinate, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return nil, err
	}
	f := s.flight()
	f.mu.Lock()
	seen := map[seam.OpaqueID]bool{}
	for _, r := range f.inbox {
		if r.principal == endpoint.PrincipalID && (r.item.State == "pending" || r.item.State == "preparing") {
			seen[r.item.ConversationID] = true
		}
	}
	f.mu.Unlock()
	ids := make([]seam.OpaqueID, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	owners := make([]seam.AttachmentCoordinate, 0, len(ids))
	for _, id := range ids {
		a, e := openAttachmentTx(ctx, nil, endpoint, id)
		if e != nil {
			return nil, e
		}
		owners = append(owners, seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision, ConversationID: id})
	}
	return owners, nil
}

func (s *Store) ReadInboxWake(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	return readInboxWakeTx(ctx, nil, producer, origin, s.transcriptFiles)
}

func readInboxWakeTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID, fileStores ...*TranscriptFiles) (out seam.InboxDelivery, err error) {
	if producer == nil || producer.store == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err = producer.validFor(producer.store); err != nil {
		return out, err
	}
	view, err := (&WorkDispatch{store: producer.store, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: origin}}).loadOrigin(ctx, q)
	if err != nil {
		return out, err
	}
	if view.kind != "wake" {
		return out, conversationMissing("inbox_origin_kind")
	}
	f := producer.store.flight()
	f.mu.Lock()
	rec := f.inbox[origin]
	if rec == nil || rec.principal != producer.identity.PrincipalID {
		f.mu.Unlock()
		return out, conversationMissing("inbox_item_missing")
	}
	out.Item = rec.item
	f.mu.Unlock()
	if out.Item.ConversationID != view.target.ConversationID {
		_, chain, resolveErr := inboxDestinationTx(ctx, q, view.target)
		if resolveErr != nil {
			return out, resolveErr
		}
		if _, qualified := chain[out.Item.ConversationID]; !qualified {
			return out, admissionProtocol("inbox_rollover_destination", "The inbox item is outside its source's committed conversation chain.")
		}
	}
	if out.Item.OperationID == "" {
		return out, nil
	}
	// A preparing claim is not a provider acceptance. Report acceptance only
	// when the operation is still known to this process.
	accepted, _, acceptErr := readAcceptedDispatch(ctx, q, out.Item.OperationID)
	if acceptErr != nil {
		producer.store.log.Debug("conversation.inbox.wake_acceptance_unknown", "module", "conversation", "item_id", origin,
			"operation_id", out.Item.OperationID, "state", out.Item.State, "cause", acceptErr.Error())
		return out, nil
	}
	if accepted.ConversationID != out.Item.ConversationID {
		return out, admissionProtocol("inbox_accepted_association", "The inbox operation acceptance does not match its item.")
	}
	out.Accepted = &accepted
	out.Result, err = readAcceptedOperationResultTx(ctx, q, accepted, 0, fileStores...)
	return out, err
}

// ReadInboxWakeTx keeps a source projection and its batch delivery in one view.
// The transaction parameter is unused (wave C removes it).
func (s *Store) ReadInboxWakeTx(ctx context.Context, _ *ledger.ReadTx, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if s == nil {
		return seam.InboxDelivery{}, admissionProtocol("transaction_owner", "The inbox store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	return readInboxWakeTx(ctx, nil, producer, origin, s.transcriptFiles)
}

// ReadInboxWakeWriteTx observes retained delivery for a caller that held a writer.
func (s *Store) ReadInboxWakeWriteTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if s == nil {
		return seam.InboxDelivery{}, admissionProtocol("transaction_owner", "The inbox store is unavailable.")
	}
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	return readInboxWakeTx(ctx, nil, producer, origin, s.transcriptFiles)
}
